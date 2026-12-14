# Opus or Sonnet? Comparing two AI models on one real bug fix

I gave the same bug fix to two AI coding agents, Claude Opus 5.5 and Claude Sonnet 5.5, and compared what each
produced and what it cost. This article covers how I set up the comparison, what can and cannot be measured, and the
results.

## The project

CCattler is an open-source container orchestrator written in Go, an alternative to Kubernetes built around facts,
rules and reconciliation. You describe the state you want in a small configuration language; the state is stored in
etcd, and controllers and node agents keep working until the machines match it.

## The task

The milestone lets team members run a command inside their own containers (`cca exec`) and read their logs. The
first review of it found a real problem: the node agent kept the command's entire output in memory, with no limit. A
command such as `yes`, which prints without end, could make the agent use gigabytes of memory.

The fix was decided before either agent started:

- **Interactive exec** keeps at most 4 MiB of output. At the limit, the agent kills the command and any processes it
  started, returns what it has marked as truncated, and the CLI exits non-zero.
- **Health-check commands** (probes) keep only the last 512 bytes, for the log. They keep reading the rest without
  storing it, and are never stopped because of their output: their exit status alone decides pass or fail.
- Both behaviours must be explicit in the runtime API, and must work on both supported container runtimes
  (containerd and nerdctl).
- The same round also asked for 12 small review findings (naming, duplication, test structure) to be fixed.

That is a good comparison task: well specified, not trivial, and touching concurrency, process management, an HTTP
API, a CLI and tests.

## The setup

- **Same role, same brief.** Both agents used the project's `lead-developer` agent definition, the same written
  brief and the same implementation workflow (OpenSpec's apply step). Only the model differed. Both ran at medium
  reasoning effort.
- **Isolated.** Each agent worked in its own git worktree, branched from the same commit. Neither could see the
  other's work.
- **Simultaneous.** Both ran at the same time on the same machine.
- **Nothing merged automatically.** A human picks a branch afterwards.

## How I measured

### Price: exact

Every API response the agent receives records its token usage, and the agent's transcript (a JSONL file) keeps
them. Summing them gives the exact token count; multiplying by the list price gives the cost.

One trap: with streaming, the transcript writes one line per content block, and several lines share the same message
ID and the same usage numbers. Counting every line overstates the cost, so count each message ID once:

```bash
jq -s '[ .[] | select(.type == "assistant" and .message.usage != null)
            | {id: .message.id, usage: .message.usage} ]
       | unique_by(.id) | map(.usage)
       | { calls:       length,
           cache_write: (map(.cache_creation_input_tokens // 0) | add),
           cache_read:  (map(.cache_read_input_tokens // 0) | add),
           output:      (map(.output_tokens // 0) | add) }' transcript.jsonl
```

Prices used (US dollars per million tokens): Opus 5.5 $4 input / $20 output, Sonnet 5.5 $2 / $10. Cache writes cost
1.25× the input price, cache reads 0.1×.

### Quality: partly measurable

Quality has no single number, so I used several checks, from most to least objective:

1. **Rerun the checks myself.** Each agent reported that its tests and linters passed. I treated those reports as
   claims and reran formatting, `go vet`, `golangci-lint` and the race-detector tests on both branches.
2. **Read the code against each requirement.** Is memory limited *while* capturing, not only after? Is the
   difference between the two policies visible in the API? Are child processes killed? Is the truncation flag
   passed all the way to the CLI?
3. **Tests written first.** Each new test should fail on the old code and pass on the new.
4. **Review findings.** Were all 12 small findings fixed, and how?

## Results

|                                 | Sonnet 5.5           | Opus 5.5             |
|---------------------------------|----------------------|----------------------|
| Cost (API list prices)          | **$2.62**            | **$9.05**            |
| Time to finish                  | 12.7 min             | 18.6 min             |
| Model calls                     | 67                   | 127                  |
| Output tokens                   | 67,612               | 111,278              |
| Cache reads                     | 7.5 M tokens         | 13.3 M tokens        |
| Diff                            | 36 files, +1232/−202 | 37 files, +1464/−307 |
| Lint and race tests (my rerun)  | pass                 | pass                 |
| Small review findings fixed     | 12 of 12             | 12 of 12             |

Opus cost about 3.5 times as much. Its price per token is twice Sonnet's, and on top of that it took nearly twice
as many turns (127 against 67) and read 1.8 times as many tokens from the cache.

**Where the money goes.** For both models, about 58% of the cost was *cache reads*: every turn re-reads the
conversation so far from the cache. Cost therefore grows with the number of turns times the size of the context, and
a model that works in more, smaller steps pays for it even when each step is cheap.

### How the code differed

Both solutions met the requirements, and on the main points they were the same: memory is limited while capturing,
the two policies are explicit types, a missing policy is refused, probes keep reading their output, and the
truncation flag reaches the CLI. The differences were in how hard the code is to misuse:

- **Opus** made the policy fields private, so a policy can only be built through its two constructors. Its probe
  buffer is allocated once at a fixed size. It merged two duplicate constants into one, and documented each review
  finding in the task list.
- **Sonnet** produced a smaller diff and added a guard Opus did not: before killing a process, it checks the process
  is still running, so a reused process ID is never killed by mistake (in practice an unlikely case).
- **Opus** also flagged a question for me: a killed background process can remain as a *zombie* (dead, but not yet
  cleaned up by its parent). It asked whether a zombie should count as "a process remaining". Sonnet's test would
  probably not notice one.

### What both missed

Both solutions find the command's child processes by walking parent links. A process that detaches from the command
(for example `(yes &)` in a shell) is not found and keeps running; memory stays limited, but the process survives. On
the nerdctl runtime, both kill only the client on the host, not the command inside the container.

When two different models miss the same thing, it is usually not the model: the spec did not ask for it. These gaps
go back to the spec, not to either agent.

## Caveats

- **One run each.** With a sample of one, the cost gap is reliable (it follows from the price and the number of
  turns), but the quality ranking is not. Another run could come out differently.
- **Run at the same time.** Both agents shared one machine, which affects wall time and test timings.
- **List prices.** The figures are API list prices. On a subscription plan, the same work costs a share of a usage
  quota instead.
- **The judge is a model too.** The comparison was prepared by a third Claude session running Opus 5.5, the same
  model as one of the two agents. The figures can be rechecked from the transcripts and the two branches, but the
  possible bias is worth stating.
- **Some tests have not run yet.** The containerd tests need root and a real containerd daemon. They will run in a
  throwaway virtual machine before release.

## Lessons

1. **Price is easy to measure exactly; quality is not.** Plan the quality checks before the run, not after.
2. **Turns drive cost.** Cache reads dominated both bills. Comparing price per token alone underestimates the gap.
3. **Agent reports are claims.** "All tests pass" means nothing until you rerun the tests.
4. **Shared misses point at the spec.** If both models skip the same case, fix the requirement.
5. **Ask before running.** My first message was "can we run two agents and compare them?" The session started both
   agents instead of answering. It cost little here, but a question is not an instruction.

## What happens next

I pick one branch. Its new tests are rerun against the old code to confirm they fail there, the containerd tests run
in an isolated virtual machine, and the milestone closes only after a full run on the test cluster. The other branch
is discarded.

Was the more expensive model worth 3.5 times the price? For this task, the gap in quality was small and the gap in
price was large. That is one data point, not a rule.
