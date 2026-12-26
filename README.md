<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/boundaries-logo-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/boundaries-logo-light.png">
    <img src="docs/assets/boundaries-logo-light.png" alt="boundaries" width="600">
  </picture>
</h1>

Boundaries learns behaviour from a reference program, the *oracle*, and
records it in a typed intermediate representation called BoundariesIR.
It compiles the same IR into native packages for Go, Python, Ruby, Rust and
TypeScript. Each package replays fixtures measured from the oracle.

For a command like `curl --version`, the observable result includes the
output on stdout and stderr and the process exit status. For an HTTP request,
it can also include the bytes that arrive at a local server.

## Install

You need Go 1.25 or later and Git. The interactive `boundaries code` terminal
runs on macOS and Linux. From the root of this source tree, run

```sh
GOBIN="$HOME/.local/bin" go install ./cmd/boundaries
export PATH="$HOME/.local/bin:$PATH"
boundaries --help
```

The terminal UI and model client libraries are included in the source tree.

## Try it with curl

This example builds a small Go command from a public curl release without a
model or an API key. Use macOS or Linux with a C compiler, CMake 3.18 or
later and curl's build dependencies, including the development libraries for
libpsl and OpenSSL.

From the directory where you want to create a new project, run

```sh
boundaries init curl-demo --name curl --targets go \
  --oracle-repo https://github.com/curl/curl.git \
  --oracle-ref curl-8_24_0
boundaries -C curl-demo work --model=
boundaries -C curl-demo oracle status
```

`init` creates the project. The name `curl` selects curl's CMake build
target. `work` fetches curl, pins the revision in
`curl-demo/ir/oracle.json` and finds the entry point in `src/tool_main.c`.
It proposes `bin/curl-ir` and pauses for permission to build and run curl.
`oracle status` shows the checkout and the saved pin.

Open the same project in the terminal to review the proposal.

```sh
boundaries -C curl-demo code --model=
```

Review the commit, build command and target. **Approval runs code on your
machine.** Type `/approve` if you trust the checkout and builder, or
`/deny` to keep execution paused. Use `/measurement` to revisit that choice.

After approval, Boundaries builds curl in a private directory, measures its
responses and generates the Go command. Type `/executable` to see the checks.
Once the command is published, type `/quit` and try it from the same shell.

```sh
./curl-demo/bin/curl-ir --help
./curl-demo/bin/curl-ir --version
boundaries -C curl-demo status --milestones
boundaries -C curl-demo verify --binary-only
```

The last command compares the installed executable with a fresh build of
the pinned oracle. At this revision the first milestone covers four cases.

```text
  PASS  go · --help
  PASS  go · --version
  PASS  go · unknown option
  PASS  go · -h
```

The help text comes from curl, so it lists options beyond the four checks.
The first executable cannot send HTTP requests. That requires additional
measurements and request-building logic.

### Beyond the first milestone

The screenshot shows a larger curl project with a C option inventory and
a loopback HTTP server. It measures URL parsing, glob expansion and request
bytes across all five targets. For example, the `-H` check compares a literal
header received by the server. Verifying `-L` also requires observing the
second request after a redirect.

![A curl run with passing executable checks on the left and verified and pending milestones on the right](docs/assets/screenshot-curl.webp)

In `code`, use `/milestones` for progress, `/executable` for process checks
and `/traces` for model calls. Open `boundaries -C curl-demo code -f` in
a second terminal to follow an active worker without steering it.

## How a project works

`-C` selects the project directory. All paths in this table are relative
to the project created by `boundaries init`.

| Path | What it contains |
| --- | --- |
| `boundaries.json` | Oracle URL, revision, targets and build settings |
| `ir/oracle.json` | The commit and content digest used for measurement |
| `compiler/oracle/` | A starter extractor for measuring additional behaviour |
| `ir/conformance/` | Inputs and expected results recorded from the oracle |
| `ir/*.bir` | Typed functions shared across targets |
| `ir/executable.json` | The measured entry point and command responses |
| `packages/` | Generated code and the host functions each target needs |
| `ir/acceptance/` | Evidence from successful executable comparisons |

The oracle checkout belongs to the new project. To use an existing Git
repository, pass its local path to `--oracle-repo`.
Use `--oracle-ref` to select a branch, tag or commit.

### BoundariesIR

A function records the source location of the behaviour it implements.
For example, this helper from the larger curl project returns the last
nonempty component of a path. For `/a/b/` it returns `b`.

```
func @basename(%path: string) -> string attributes { oracle = "src/tool_operate.c:operate", public = false } {
  %parts := core.split (%path, "/")
  %last := core.literal ""
  core.for %p in %parts {
    %nonempty := core.ne (%p, "")
    core.if %nonempty {
      %last = core.copy (%p)
    }
  }
  core.return %last
}
```

`:=` declares a binding and `=` updates it. The checker verifies types,
control flow and oracle attribution before compilation. Run
`boundaries ir ops` for the operation reference. Each new project also
includes a language guide under `ir/spec/`.

### Choose a public API

Public functions default to the package root. Add `namespace = "wire"`
to a public function to expose it through a submodule. For example, this
declaration puts both `pack` and `Packet` in `wire` if no other public
signature uses the record.

```
record @Packet { value: bytes }

func @pack(%value: bytes) -> @Packet attributes { oracle = "packet.go:Pack", namespace = "wire" } {
  %packet := core.record @Packet (%value)
  core.return %packet
}
```

The compiler follows each target's public signatures through record fields,
lists and optionals. A type shared between modules lives at the package root.
Implementation-only records stay private. For an explicit guarantee, set
`public = false` on a record to reject any public use or `public = true` to
keep a standalone root export. Code upgrading from a version that exported
every record should mark standalone public types before recompiling.

`API.md` and `boundaries-capabilities.json` show the resulting bindings.
When adopting namespaces in an existing project, update the hand-written
entry points as described in `ir/spec/backend.md`.

### Measurement and verification

For a library, configure the extractor to call the pinned oracle with
representative inputs. For example, a URL glob extractor can record that
`http://x/[01-03]` expands to `http://x/01`, `http://x/02` and `http://x/03`.
Once the extractor and inventory are configured, record the fixtures and
create the initial contract from the project directory.

```sh
boundaries oracle measure
boundaries contract inventory
```

The contract starts with each symbol marked as planned. Implement the
measured functions in `ir/*.bir` or use the learner below. Record each
implemented symbol's IR binding in `ir/contract.json`, then check the result.

```sh
boundaries ir check --strict
boundaries compile
boundaries verify --require-toolchains
```

`compile` regenerates the core of each target package and preserves the
project's hand-written host code. `verify` checks the pin, fixtures,
generated files, provenance and contract, then reports the results for
each target. Without `--require-toolchains`, missing toolchains are reported
as skipped. The target runners use Go, Python 3, Ruby 3.2+, Rust with Cargo
and Node.js 22.18+ for TypeScript.

### Model-assisted learning

An empty `--model=` disables model calls. For model-assisted work, open
`/config` in `code` to review provider settings. For example, `/config fireworks`
uses `FIREWORKS_API_KEY` and `FIREWORKS_API_URL`. Provider calls can include
oracle source and fixtures and may incur charges.

With a configured model, `boundaries oracle plan --focus "URL parsing"`
inspects source and writes a proposal to the project's `docs/NEXT-MILESTONE.md`.
The default planner uses ReAct. Select `--planner rlm` to try the
experimental RLM planner with Deno 2.

For projects with a probe, `boundaries learn --extract 3 --from-plan`
measures and learns up to three supported functions from the reviewed plan.
The learner feeds checker and fixture failures back into the next attempt.
Use `boundaries work` to continue across milestones, or `--rounds 1` to limit
the run. `boundaries work steer "discover first"` asks the worker to focus on
discovery.

## Command-line help

Run `boundaries --help` after installation or `go run ./cmd/boundaries/ --help`
from the source tree.

```text
boundaries: learn an oracle's behaviour into an IR and compile it into native packages.

Start with an oracle:

  boundaries init [dir] --oracle-repo URL [--oracle-ref REF]
  boundaries code                   inspect the pin, approve measurement and follow the worker

Individual commands:

  boundaries init <dir>             scaffold a project (oracle, IR, specs, docs, skills, Taskfile)
  boundaries oracle add             clone the oracle under repos/ and pin it
  boundaries oracle measure         run the extractor; it measures the oracle into ir/conformance/
  boundaries oracle plan            propose a milestone with --planner react or rlm
  boundaries contract inventory     list the oracle's public surface into ir/contract.json
  boundaries ir check               validate the IR (--strict for advisory findings)
  boundaries ir explain SYMBOL|FILE inspect a symbol or a checked artifact (--format bir|json)
  boundaries ir explain --command PATH  follow one bound command through its decisions and effects
  boundaries ir ops --dialect NAME  list the operations and operand types in a dialect
  boundaries compile                emit packages/<target> from the IR
  boundaries verify                 fixtures, drift, provenance, conformance, contract, pin and configured binary
  boundaries verify --binary-only   compare the installed application with the pinned executable
  boundaries status                 report every claim separately, or list milestone progress with --milestones
  boundaries status --commands      show executable coverage and current acceptance evidence
  boundaries ownership              the reviewed ledger: decisions the IR owns, decisions left in shells
  boundaries balance                measure IR against shell decisions; rank shell logic to move into the IR
  boundaries learn                  drive a model to transcribe planned symbols, with the gate as its repair loop
  boundaries advance                plan, learn, and verify successive extraction milestones
  boundaries goal                   pursue or resume a verified roadmap goal
  boundaries work                   work through the roadmap with live progress
  boundaries work --handoff ID      request a command milestone from this or the next roadmap worker
  boundaries work --discover-only   save proposed IR milestones before implementing
  boundaries work --explore         review oracle decisions and propose tests with DSPi
  boundaries work steer             send guidance or constraints to the saved work goal
  boundaries code                   open the terminal frontend for work and steering
  boundaries code -f                follow work in a read-only terminal
  boundaries gepa                   tune and compare IR transcription prompts offline
  boundaries handoff                record a checkpoint in docs/history and HANDOFF.md

Other commands:

  boundaries oracle status|pin|fetch
  boundaries contract sync|check
  boundaries ir fmt [--check] [files] | explain <symbol> | ops
  boundaries conformance [--targets a,b] [--validate]
  boundaries audit [--targets a,b]
  boundaries target add <name>
  boundaries skills install
  boundaries version

Flags common to project commands: -C <dir> runs in another directory.
```

## License

Copyright 2026 Waldemar Quevedo.

Boundaries is licensed under the [Apache License 2.0](LICENSE). Vendored
libraries under `internal/` keep their own licenses.

The Boundaries license places no conditions on the code and project files
that Boundaries generates for you, including the runtime helpers and scaffold
templates copied into them. You may license that output as you choose.
Material derived from an oracle may still be subject to the oracle's license.
