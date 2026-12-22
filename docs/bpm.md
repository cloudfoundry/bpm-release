# bpm

bpm, as the README outlines, is a stepping stone to isolate collocated BOSH
jobs from one another. Ideally, this project should not exist and instead we
should use an existing container scheduler. However, we have a huge number of existing
BOSH releases which would benefit from this isolation. bpm provides a
straightforward but opinionated runtime for existing BOSH jobs.

This document, along with the others in the same directory, is the de-facto
source of documentation for bpm. This file in particular introduces some of the
nouns and semantics used by bpm.

## Entities

### Jobs

Jobs in bpm are semantically identical to those in BOSH. A job is an
independently schedule-able server or collection of servers which provide some
kind of service. Jobs can be collocated with other jobs, but should not require
this. They should be able to speak over the network to wherever the other job
is located. However, a minority jobs are designed to be deployed as a sidecar
to other jobs, so this definition isn't perfect.

bpm isolates collocated jobs from one another. Namespaces are applied to the
host filesystem and process tables such that jobs are not aware of each other.
Performance isolation can be enabled on jobs to prevent them starving their
neighbors of shared physical resources.

Notably, the network is not namespaced due to complexities it would introduce
around service discovery. For example, if a process ends up listening on a
different port externally than in its namespace then how does it know what to
advertise to its service discovery registry? This pattern of allowing traffic
over `localhost` also allows for the use of the popular sidecar proxy pattern
i.e. Envoy, linkerd, Istio.

### Processes

Jobs can be made up of multiple processes, though most jobs will only have a single
process. Processes are isolated from one another and can have independent
performance restrictions imposed upon them but processes do share portions of
the filesystem. Processes are *always* collocated on the same machine as each
other.

Due to how common the case of a single process per job is you can generally
omit the process argument from many of the `bpm` commands. In this case the job
name is reused as the process name.

### Waiting for a Process to be Ready

`bpm start <job> [-p <process>]` returns as soon as the process is running.
`bpm start --wait-ready <job> [-p <process>]` returns only once the process is
ready, which lets whatever started it, such as a supervisor starting jobs in
dependency order, know when it can start whatever depends on it. If the process
is already running, `--wait-ready` waits for it to become ready without
starting it again. Before returning it also makes sure the process's pid file
names the container's init process, rewriting it if it is missing or different.
`bpm stop` removes the pid file even when the container is already gone.

A process is ready as soon as it is running unless its `bpm.yml` has a
`ready_check`:

```yaml
processes:
- name: server
  executable: /var/vcap/packages/server/bin/server
  ready_check:
    executable: /var/vcap/packages/server/bin/healthy
    args: [--port, "8080"]
  ready_timeout: 90s
```

A `ready_check` has an `executable` and optional `args`, like a process. It is
run directly, not through a shell, inside the process's container with the
process's user, environment, working directory and volumes. BPM runs it about
once per second until it exits `0`. Each failed attempt is logged to `bpm.log`
with its exit error and output; BPM keeps at most 64 KiB of output per attempt.

`--wait-ready` exits non-zero if the process stops, or is stopped with
`bpm stop`, while BPM is waiting, and if it receives `SIGTERM` or `SIGINT`
(printing the last output of the check). In the last case it exits `143` or
`130` respectively, the status of a process ended by that signal, and does not
stop the process; use `bpm stop` for that. A systemd unit that runs it can
list that status in `SuccessExitStatus=` so that stopping the unit while it
waits is not a failure. `bpm stop` does not have to wait for
`bpm start --wait-ready` to finish.

BPM does not enforce `ready_timeout`, which defaults to `5m`: it is
validated when `bpm.yml` is loaded and is the time the caller of
`bpm start --wait-ready` should allow before giving up on the process.
