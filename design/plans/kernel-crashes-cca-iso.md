# Kernel crashes on cca-iso-worker-1, 2026-12-27

A record, not a CCattler defect. Kept apart from M372 (user decision, 2026-12-27): nothing so far ties the crashes to M372 or to eBPF.

**When a test reports `process did not end within 10s after SIGKILL`, read the kernel log of that node first**
(`sudo journalctl -k | grep -A60 "BUG: kernel"`), before treating it as a defect in CCattler's stop.

| | Crash 1 | Crash 2 |
|---|---|---|
| Time (UTC) | 11:34:40.033 | 12:21:45.364 |
| Process | `sleep`, PID 67646, ending normally (`exit_group`) | `whoami`, PID 4936, killed by a signal |
| Place in the kernel | `acct_collect`, called from `do_exit` | `_raw_spin_lock` below `fsnotify_unmount_inodes`, while the last mount of the exiting process was removed |
| CCattler build | 803d6d20d8c8, from before M372 | e643de380685, M372 |
| Data plane, eBPF programs of CCattler | nftables, none loaded in that boot | nftables, none loaded in that boot |
| Situation | agent killed at 11:34:01 and started again; the init step `sleep 4242` of `m372oldk-e6c9b278f7` had begun again at 11:34:35. Whether the crashed `sleep` belonged to a container or to the measuring script on the node (`sleep 0.2`, five times a second) is not known | orderly agent stop at 12:21:44: all containers were being stopped at once. The process belonged to `m356-new-2` |
| Consequence | an ordinary reboot at 11:35:04 finished its shutdown at 11:35:12 and the machine came back only at 11:41 (probably caused by the crash, not proven) | "Fixing recursive fault but reboot is needed!": a defunct process, `process did not end within 10s after SIGKILL` in every try from 12:24:54, `sync` hung. CCattler started no second container and kept the ID and address |
| Ended by | that reboot | a reset at 12:28, after which all instances ran again |

**Machine:** vmherd VM (QEMU, 2 CPUs), Ubuntu, kernel `7.0.0-48-generic #48-Ubuntu SMP PREEMPT_DYNAMIC Wed Dec 2 13:12:37 UTC 2026`, not tainted;
containerd 2.2.2-0ubuntu1.2, runc 1.4.0-0ubuntu1. `7.0.0-38` is installed too, but was not tried.
No crash is in the logs of cca-iso-ctrl and cca-iso-worker-2, nor in the later runs of the day, including those with eBPF.

**Not known:** the cause; whether both have the same one; whether the kernel or the virtual machine is at fault. Two null pointers in
unrelated places, both while a process ended.

**If it comes back:** keep the kernel log, note build, data plane and what was being stopped, then reset the machine. A run on a node
that has crashed proves nothing, neither a pass nor a failure.

## Crash 1

```
11:34:40.033476 BUG: kernel NULL pointer dereference, address: 0000000000000048
11:34:40.033838 #PF: supervisor read access in kernel mode
11:34:40.034073 #PF: error_code(0x0000) - not-present page
11:34:40.034283 PGD 0 P4D 0 
11:34:40.034404 Oops: Oops: 0000 [#1] SMP PTI
11:34:40.034461 CPU: 0 UID: 0 PID: 67646 Comm: sleep Not tainted 7.0.0-48-generic #48-Ubuntu PREEMPT(lazy) 
11:34:40.034512 Hardware name: QEMU Standard PC (Q35 + ICH9, 2009), BIOS 1.16.3-debian-1.16.3-2 04/01/2014
11:34:40.034546 RIP: 0010:acct_collect+0x193/0x220
11:34:40.034587 Code: 00 48 89 85 78 ff ff ff 0f 1f 44 00 00 49 8d 85 90 01 00 00 48 89 c7 48 89 85 60 ff ff ff e8 34 5f 1a 01 66 90 45 31 e4 eb 07 <4c> 03 60 08 4c 2b 20 48 c7 c6 ff ff ff ff 48 8d bd 78 ff ff ff e8
11:34:40.034621 RSP: 0018:ffffcba2ca51fa10 EFLAGS: 00010202
11:34:40.034666 RAX: 0000000000000040 RBX: ffff8af9cc720000 RCX: 0000000000000000
11:34:40.034729 RDX: 0000000000000000 RSI: 0000000000000000 RDI: 0000000000000000
11:34:40.034836 RBP: ffffcba2ca51fab0 R08: 0000000000000000 R09: 0000000000000000
11:34:40.034881 R10: 0000000000000000 R11: 0000000000000000 R12: 0000000000b43000
11:34:40.034923 R13: ffff8af98a92b800 R14: 0000000000000000 R15: ffff8af98a245500
11:34:40.034957 FS:  00007410170bd080(0000) GS:ffff8afa6c9f6000(0000) knlGS:0000000000000000
11:34:40.035002 CS:  0010 DS: 0000 ES: 0000 CR0: 0000000080050033
11:34:40.035038 CR2: 0000000000000048 CR3: 0000000147b8c001 CR4: 0000000000172ef0
11:34:40.035495 Call Trace:
11:34:40.035572  <TASK>
11:34:40.035623  do_exit+0x1a1/0x4a0
11:34:40.035671  do_group_exit+0x2d/0xb0
11:34:40.035715  __x64_sys_exit_group+0x18/0x20
11:34:40.035765  x64_sys_call+0x14a0/0x2390
11:34:40.035814  do_syscall_64+0x105/0x580
11:34:40.035860  ? xas_load+0x11/0x100
11:34:40.035904  ? xas_find+0x84/0x1c0
11:34:40.035943  ? next_uptodate_folio+0xa9/0x370
11:34:40.035997  ? _raw_spin_unlock+0xe/0x40
11:34:40.036041  ? filemap_map_pages+0x319/0x490
11:34:40.036228  ? do_read_fault+0x10a/0x280
11:34:40.036290  ? _raw_spin_unlock+0xe/0x40
11:34:40.036331  ? do_anonymous_page+0x105/0x4d0
11:34:40.036380  ? do_fault+0x16c/0x2a0
11:34:40.036419  ? pte_offset_map_rw_nolock+0x20/0xa0
11:34:40.036453  ? handle_pte_fault+0x141/0x1f0
11:34:40.036502  ? __handle_mm_fault+0x493/0x720
11:34:40.036556  ? count_memcg_events+0x103/0x250
11:34:40.036595  ? handle_mm_fault+0x1be/0x2e0
11:34:40.036633  ? arch_exit_to_user_mode_prepare.isra.0+0xd/0x100
11:34:40.036677  ? irqentry_exit+0x97/0x6f0
11:34:40.036725  ? exc_page_fault+0x94/0x1e0
11:34:40.036766  entry_SYSCALL_64_after_hwframe+0x76/0x7e
11:34:40.036815 RIP: 0033:0x741016ef72d8
11:34:40.036862 Code: e1 04 00 66 2e 0f 1f 84 00 00 00 00 00 0f 1f 44 00 00 f3 0f 1e fa 48 8b 35 1d ab 11 00 eb 04 0f 1f 00 f4 b8 e7 00 00 00 0f 05 <48> 3d 00 f0 ff ff 76 f0 f7 d8 64 89 06 eb e9 66 0f 1f 84 00 00 00
11:34:40.036907 RSP: 002b:00007ffe39bdee58 EFLAGS: 00000206 ORIG_RAX: 00000000000000e7
11:34:40.036988 RAX: ffffffffffffffda RBX: 0000741017013f88 RCX: 0000741016ef72d8
11:34:40.037059 RDX: 00007410170bd388 RSI: fffffffffffffb08 RDI: 0000000000000000
11:34:40.037131 RBP: 00007ffe39bdeeb0 R08: 0000000000000000 R09: ba5a1bbe97b85ab4
11:34:40.037215 R10: 00007ffe39bdeca0 R11: 0000000000000206 R12: 0000000000000001
11:34:40.037254 R13: 0000000000000000 R14: 0000741017012680 R15: 0000741017013fa0
11:34:40.037295  </TASK>
11:34:40.037335 Modules linked in: nft_hash nft_redir vxlan ip6_udp_tunnel udp_tunnel nft_nat nft_numgen nf_log_syslog nft_log nft_limit nft_masq nft_ct dummy nft_chain_nat xt_MASQUERADE nf_nat nf_conntrack nf_defrag_ipv6 nf_defrag_ipv4 xt_comment nft_compat x_tables veth nf_tables qrtr overlay rpcsec_gss_krb5 auth_rpcgss nfsv4 nfs lockd grace nfnetlink cfg80211 intel_rapl_msr intel_rapl_common kvm_intel kvm isofs irqbypass rapl sunrpc i2c_i801 i2c_smbus vga16fb vgastate i2c_mux binfmt_misc lpc_ich nls_iso8859_1 cirrus_qemu joydev input_leds mac_hid 9p sch_fq_codel efi_pstore dm_multipath vmw_vsock_virtio_transport vmw_vsock_virtio_transport_common vsock hid_generic usbhid hid ahci 9pnet_virtio 9pnet psmouse ghash_clmulni_intel libahci netfs serio_raw br_netfilter bridge stp llc msr dmi_sysfs qemu_fw_cfg virtiofs virtio_rng autofs4 aesni_intel
11:34:40.037448 CR2: 0000000000000048
11:34:40.037503 ---[ end trace 0000000000000000 ]---
```

## Crash 2

```
12:21:45.364180 BUG: kernel NULL pointer dereference, address: 0000000000000058
12:21:45.364390 #PF: supervisor write access in kernel mode
12:21:45.364657 #PF: error_code(0x0002) - not-present page
12:21:45.365196 PGD 0 P4D 0 
12:21:45.366522 Oops: Oops: 0002 [#1] SMP PTI
12:21:45.366605 CPU: 1 UID: 0 PID: 4936 Comm: whoami Not tainted 7.0.0-48-generic #48-Ubuntu PREEMPT(lazy) 
12:21:45.366631 Hardware name: QEMU Standard PC (Q35 + ICH9, 2009), BIOS 1.16.3-debian-1.16.3-2 04/01/2014
12:21:45.366661 RIP: 0010:_raw_spin_lock+0x13/0x60
12:21:45.366682 Code: 1f 84 00 00 00 00 00 90 90 90 90 90 90 90 90 90 90 90 90 90 90 90 90 0f 1f 44 00 00 65 ff 05 14 c2 cc 01 31 c0 ba 01 00 00 00 <f0> 0f b1 17 75 1b 31 c0 31 d2 31 c9 31 f6 31 ff 45 31 c0 45 31 c9
12:21:45.366710 RSP: 0018:ffffce2e05f93b00 EFLAGS: 00010246
12:21:45.366731 RAX: 0000000000000000 RBX: ffff8a44c68f1800 RCX: 0000000000000000
12:21:45.366751 RDX: 0000000000000001 RSI: 0000000000000000 RDI: 0000000000000058
12:21:45.366771 RBP: ffffce2e05f93b38 R08: 0000000000000000 R09: 0000000000000000
12:21:45.366789 R10: 0000000000000000 R11: 0000000000000000 R12: 000000000000004f
12:21:45.366808 R13: 0000000000000040 R14: 0000000000000000 R15: 0000000000000009
12:21:45.366827 FS:  0000000000000000(0000) GS:ffff8a458e6f6000(0000) knlGS:0000000000000000
12:21:45.366844 CS:  0010 DS: 0000 ES: 0000 CR0: 0000000080050033
12:21:45.366864 CR2: 0000000000000058 CR3: 0000000117444006 CR4: 0000000000172ef0
12:21:45.366884 Call Trace:
12:21:45.366902  <TASK>
12:21:45.367649  ? fsnotify_unmount_inodes+0xb8/0x130
12:21:45.367700  fsnotify_sb_delete+0x37/0x140
12:21:45.367724  ? __radix_tree_delete+0x99/0x140
12:21:45.367744  ? __call_rcu_common+0xcc/0x380
12:21:45.367765  generic_shutdown_super+0x27/0x1b0
12:21:45.367785  ? call_rcu+0x31/0x50
12:21:45.367810  kill_anon_super+0x18/0x80
12:21:45.367831  deactivate_locked_super+0x3e/0xf0
12:21:45.367850  deactivate_super+0x4b/0x60
12:21:45.367878  cleanup_mnt+0xe2/0x160
12:21:45.367909  __cleanup_mnt+0x12/0x20
12:21:45.367977  task_work_run+0x62/0xa0
12:21:45.368000  do_exit+0x21a/0x4a0
12:21:45.368018  do_group_exit+0x2d/0xb0
12:21:45.368038  ? _raw_spin_unlock_irq+0xe/0x50
12:21:45.368061  get_signal+0x7f5/0x830
12:21:45.368080  arch_do_signal_or_restart+0x36/0x110
12:21:45.368098  exit_to_user_mode_loop+0x8f/0x540
12:21:45.368116  do_syscall_64+0x22f/0x580
12:21:45.368134  ? switch_fpu_return+0x64/0x110
12:21:45.368150  ? __x64_sys_nanosleep+0xb0/0xf0
12:21:45.368169  ? arch_exit_to_user_mode_prepare.isra.0+0xc3/0xe0
12:21:45.368189  ? do_syscall_64+0x140/0x580
12:21:45.368213  ? arch_exit_to_user_mode_prepare.isra.0+0xc3/0x100
12:21:45.368234  ? irqentry_exit+0x97/0x6f0
12:21:45.368254  ? generic_smp_call_function_single_interrupt+0x13/0x20
12:21:45.368274  ? sysvec_call_function_single+0x54/0xd0
12:21:45.368292  entry_SYSCALL_64_after_hwframe+0x76/0x7e
12:21:45.368310 RIP: 0033:0x490503
12:21:45.368329 Code: Unable to access opcode bytes at 0x4904d9.
12:21:45.368349 RSP: 002b:000018ad88a87e68 EFLAGS: 00000246 ORIG_RAX: 00000000000000ca
12:21:45.368365 RAX: fffffffffffffdfc RBX: 0000000000000000 RCX: 0000000000490503
12:21:45.368383 RDX: 0000000000000000 RSI: 0000000000000080 RDI: 0000000000fb8080
12:21:45.368404 RBP: 000018ad88a87eb0 R08: 0000000000000000 R09: 0000000000000000
12:21:45.368424 R10: 000018ad88a87ea0 R11: 0000000000000246 R12: 000018ad88a87ea0
12:21:45.368440 R13: 000018ad88a9c001 R14: 000018ad88a605a0 R15: ffffffffffffffff
12:21:45.368458  </TASK>
12:21:45.368489 Modules linked in: xt_MASQUERADE xt_comment nft_compat x_tables veth nft_hash nft_redir vxlan ip6_udp_tunnel udp_tunnel nft_nat nft_numgen nf_log_syslog nft_log nft_limit nft_masq nft_ct nft_chain_nat nf_nat nf_conntrack nf_defrag_ipv6 nf_defrag_ipv4 dummy nf_tables qrtr overlay rpcsec_gss_krb5 auth_rpcgss nfsv4 nfs lockd grace intel_rapl_msr intel_rapl_common kvm_intel kvm irqbypass nfnetlink rapl cfg80211 i2c_i801 i2c_smbus vga16fb i2c_mux vgastate isofs lpc_ich sunrpc binfmt_misc nls_iso8859_1 cirrus_qemu input_leds joydev mac_hid 9p sch_fq_codel efi_pstore dm_multipath vmw_vsock_virtio_transport vmw_vsock_virtio_transport_common vsock hid_generic usbhid hid 9pnet_virtio ghash_clmulni_intel 9pnet psmouse netfs ahci libahci serio_raw br_netfilter bridge stp msr llc dmi_sysfs qemu_fw_cfg virtiofs virtio_rng autofs4 aesni_intel
12:21:45.368595 CR2: 0000000000000058
12:21:45.368626 ---[ end trace 0000000000000000 ]---
```
