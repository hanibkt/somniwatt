# Contributing

You need Go 1.25 or later and Node.js. No GPU is needed: the agent has a simulator.

```sh
make build
make demo-server                          # one terminal, then open http://127.0.0.1:8090
make demo-agent                           # another terminal
make test
```

## Where help matters most

- **Try it on real machines.** It has not run on a real Slurm cluster yet. Tell us what broke,
  your GPU models and your Slurm version. Remove private names first.
- Match Slurm GPU numbers with NVML numbers on machines where they differ.
- Read jobs with `scontrol --json`, so that a line break in a job name cannot forge a record.
- Kubernetes support.

## Rules

- Never collect user names, job names, commands, scripts or paths. The tests check it.
- Never cancel a job. Never act on a machine without a person's approval.
- Numbers must be right, and never flattering. Say when something is an estimate.
- Add a test with each fix. Open an issue before a large change.

Contributions are under the [Apache License 2.0](LICENSE).
