// Package codebox is code mode's sandbox: the agent.CodeRuntime that runs a
// model's script. A Pool keeps a few children of the brain's own binary,
// each started as `brain codebox` with nothing of the brain's in its
// environment (only TZ=UTC) and running many cells at once, every cell in a
// fresh goja VM.
//
// What holds a script in, and what does not:
//
//   - The VM gives a script JavaScript's built-ins and three functions of
//     ours: __call, console and print. It has no file, socket, environment,
//     timer or import. A call goes out as a line to the brain, which makes
//     it on the run's own wrapped tool (its grant, gate and token are the
//     brain's), so a child holds no credential and runs no tool.
//   - goja is not a security boundary: it is memory-safe Go, but it was not
//     written to hold hostile code, and it cannot interrupt a regular
//     expression mid-match or cap a VM's memory. The child process is the
//     boundary for time and memory: the brain kills it 2 s past a script's
//     compute, and it holds itself to its memory (an OOM score of 1000,
//     RLIMIT_DATA a quarter above its cap, its resident memory read every
//     5 ms). A child that dies takes every cell in it, and each is told why.
//     That is on Linux, in a release build; a build with -race cannot run
//     under RLIMIT_DATA and goes without it, and on a developer's Mac only
//     the 5 ms watch holds.
//   - A child runs as the brain's user, with no seccomp filter and no
//     network namespace of its own. A bug in goja that let a script out of
//     its VM would reach what that user can: the other cells' scripts and
//     results in the child, the files the brain may read, and other
//     processes of that user, the brain's environment among them
//     (/proc/<pid>/environ). That is the risk left, and why a child has
//     nothing of its own to steal.
//
// A script's compute is the time it holds, not CPU time: under contention a
// cell gets less CPU within it, and is timed out sooner in work done. Its
// Date is frozen at the cell's start, in UTC, and its Math.random seeded,
// so a cell run again makes the same calls.
package codebox
