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

### Foreground processes under systemd

`bpm run --systemd <job> -p <process>` is intended for a systemd unit with
`Type=notify`. BPM sends `READY=1` when the process is running and its optional
`ready_check` succeeds. Checks run inside the container once per second; each
failed attempt is logged to `bpm.log` with its exit error and output. Like a
process, a check has an `executable` and optional `args`
(`ready_check: {executable: /var/vcap/packages/x/bin/check, args: [--port, "8080"]}`);
it is run directly, not through a shell, with the process's user,
environment, working directory and volumes. `ready_timeout` defaults to `5m`.
BPM validates and logs this value, but does not set or enforce the systemd
unit's `TimeoutStartSec`. For a manually authored unit, set
`TimeoutStartSec=5min` by default, or set it to the configured `ready_timeout`
value. `NOTIFY_SOCKET` alone does not enable systemd behavior.

On SIGTERM, `bpm run --systemd` sends the configured shutdown signal, waits up
to 15 seconds, and then forcefully removes the container. A requested stop
returns success and logs the workload's actual exit status. Use
`KillMode=mixed`, `TimeoutStopSec=20s`, and
`ExecStopPost=bpm stop <job> -p <process>` so systemd can stop the foreground
runner and clean up a leftover container after a forced kill.

Under systemd, runc places each workload in a sibling scope, outside the
`bpm run` service cgroup. BPM's `limits` apply to that scope. Unit-level
`MemoryMax=`, `CPUQuota=`, and resource accounting do not cover the workload;
configure workload limits in `bpm.yml`.

Due to how common the case of a single process per job is you can generally
omit the process argument from many of the `bpm` commands. In this case the job
name is reused as the process name.
