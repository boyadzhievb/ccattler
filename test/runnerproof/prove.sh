#!/usr/bin/env bash
# M385 task 1.1: proves that a clean machine can run CCattler with one of its container runtimes.
# Usage (root): prove.sh containerd|container CCA ETCD PROBE WORK_DIRECTORY. No fallback: what is missing ends it.
set -euo pipefail
RUNTIME="$1" CCA="$2" ETCD="$3" PROBE="$4" WORK="$5"
HERE="$(cd "$(dirname "$0")" && pwd)"
NERDCTL_VERSION=2.4.5
NERDCTL_SHA256=b1469806059d46646877fe02981a943d41a35c99cf87d1fc18966ac893bcf9b1
CLUSTER_CIDR=10.61.0.0/16 VIP_CIDR=10.171.0.0/24 SERVICE=contract-echo PORT=8181 NODE=contract-node
IMAGE=contract.local/probe:v1
mkdir -p "$WORK"
cd "$WORK"

say() { echo "==> $*"; }
# blocked ends the proof: the infrastructure did not do its part.
blocked() { echo "BLOCKED ($RUNTIME): $*"; for log in server agent; do echo "--- $log"; tail -25 "$WORK/$log.log" 2>/dev/null || true; done; exit 2; }
# wait_for LIMIT_SECONDS WHAT COMMAND... waits until the command succeeds.
wait_for() { local limit="$1" what="$2"; shift 2
    for ((second = 0; second < limit; second++)); do if "$@" >/dev/null 2>&1; then say "$what after $second s"; return; fi; sleep 1; done
    blocked "$what did not happen within $limit s"; }

say "the machine as it is"
uname -r; . /etc/os-release; echo "$PRETTY_NAME"
for tool in docker containerd runc nft iptables nerdctl; do printf '%-10s %s\n' "$tool" "$(command -v "$tool" || echo -)"; done
systemctl is-active docker containerd || true
echo "br_netfilter: $(lsmod | grep -c '^br_netfilter' || true); unprivileged namespaces restricted: $(sysctl -n kernel.apparmor_restrict_unprivileged_userns 2>/dev/null || echo unknown)"
iptables -S FORWARD 2>/dev/null | head -5 || true

say "containerd, runc, nerdctl and the network plugins: nerdctl-full $NERDCTL_VERSION"
systemctl stop docker.socket docker containerd 2>/dev/null || true
curl -fsSL --retry 3 -o full.tgz "https://github.com/containerd/nerdctl/releases/download/v$NERDCTL_VERSION/nerdctl-full-$NERDCTL_VERSION-linux-amd64.tar.gz"
echo "$NERDCTL_SHA256  full.tgz" | sha256sum -c - || blocked "checksum of nerdctl-full"
tar -xzf full.tgz -C /usr/local
mkdir -p /opt/cni/bin && cp /usr/local/libexec/cni/* /opt/cni/bin/
nohup /usr/local/bin/containerd >containerd.log 2>&1 &
wait_for 30 "containerd answers" /usr/local/bin/ctr version
/usr/local/bin/containerd --version; /usr/local/bin/nerdctl --version; /usr/local/bin/runc --version | head -1

say "kernel settings"
modprobe br_netfilter || blocked "br_netfilter cannot be loaded"
sysctl -w net.ipv4.ip_forward=1 net.bridge.bridge-nf-call-iptables=1
nft list ruleset >/dev/null || blocked "nft does not work"

say "the cluster"
"$CCA" --version 2>/dev/null || "$CCA" version
nohup "$ETCD" --data-dir "$WORK/etcd" >etcd.log 2>&1 &
wait_for 30 "etcd answers" curl -fs http://127.0.0.1:2379/health
ADDRESS=$(ip -4 route get 192.0.2.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')
mkdir -p /etc/ccattler && head -c 32 /dev/urandom >/dev/null
[ -e /etc/ccattler/secret-root.key ] || "$CCA" secret generate-root-key || true
nohup "$CCA" server --endpoints http://127.0.0.1:2379 --cluster-cidr "$CLUSTER_CIDR" --vip-cidr "$VIP_CIDR" --node-id "$NODE" >server.log 2>&1 &
wait_for 40 "the server answers" curl -s -o /dev/null http://127.0.0.1:9770/
python3 "$HERE/image.py" "$PROBE" "$IMAGE" image.tar
for namespace in ccattler default; do /usr/local/bin/ctr -n "$namespace" images import image.tar; done
nohup "$CCA" agent --node-id "$NODE" --endpoints http://127.0.0.1:2379 --runtime "$RUNTIME" --dataplane nftables \
    --advertise-address "$ADDRESS" --cluster-cidr "$CLUSTER_CIDR" >agent.log 2>&1 &

printf 'service %s {\n    image "%s"\n    instances 1\n    expose %s\n}\n' "$SERVICE" "$IMAGE" "$PORT" >echo.cca
cat echo.cca
TOKEN_FILE=/etc/ccattler/local-token
wait_for 20 "the local token is there" test -s "$TOKEN_FILE"
"$CCA" apply echo.cca || blocked "cca apply"
# status prints the cluster's status as JSON.
status() { printf 'Authorization: Bearer %s\n' "$(cat "$TOKEN_FILE")" | curl -fs -H @- http://127.0.0.1:9770/api/status; }
running() { status | jq -e --arg s "$SERVICE" '.instances[] | select(.service == $s and .state == "running" and (.ip // "") != "")'; }
wait_for 90 "the instance runs" running
running | jq -c .
ip=$(running | jq -r .ip) instance=$(running | jq -r .id)
vip=$(status | jq -r --arg s "$SERVICE" '.networking[] | select(.service == $s) | .vip')
say "instance $instance at $ip, service address $vip:$PORT"
wait_for 20 "the container answers at its IP" curl -fs -m 2 "http://$ip:$PORT/"
wait_for 20 "the service address answers from the machine" curl -fs -m 2 "http://$vip:$PORT/"

say "what the container sees"
curl -fs "http://$ip:$PORT/interfaces"
for target in "127.0.0.1:$PORT" "$ip:$PORT" "$vip:$PORT"; do printf '%-22s %s\n' "$target" "$(curl -fs -m 5 "http://$ip:$PORT/call?to=$target")"; done
say "PROVEN ($RUNTIME): a container made by CCattler runs here"
