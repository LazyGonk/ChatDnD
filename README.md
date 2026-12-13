# ChatDnD

**v0.0.1**

Minimal self-contained chat bot: one binary, one JSON config, no built-in persona.

Supplied Prompt: Chatbot must roll d20 against your stats and only answers helpfully on failure.

![ChatDnD screenshot](media/screenshot.jpg)


## Build

Requires Go 1.21 or newer. The project has no dependencies, so all you need is the Go toolchain:

```
go build -trimpath -o ChatDnD .
```

On Windows use `ChatDnD.exe` as the output name:

```
go build -trimpath -o ChatDnD.exe .
```

CI (`.github/workflows/build.yml`) builds, vets and tests on Windows amd64 and Linux amd64, and cross-builds the macOS arm64/amd64 pair on Linux (no cgo, so no macOS runner is needed); every run uploads workflow artifacts, and a `v*` tag additionally publishes a GitHub Release with the four binaries attached. Release assets are named `ChatDnD-<os>-<arch>` (`ChatDnD-windows-amd64.exe` on Windows).

## Run

```
cp config.example.json config.json
./ChatDnD
```

On Windows use `copy config.example.json config.json` and `ChatDnD.exe`.

`config.json` is looked up next to the executable, or pass `-config path/to/config.json`. When a config is given, `system_prompt_file` and `history_file` are resolved relative to the config file's directory.

## Version

Current release: **v0.0.1**. Print it with `./ChatDnD -version`.

The default lives in `version.go`. CI injects the git tag into `v*` builds, and you can override it locally:

```
go build -trimpath -ldflags "-X main.version=1.2.3" -o ChatDnD .
```

## Development

```
gofmt -l .
go vet ./...
go test ./...
```

The unit tests cover dice parsing, tool dispatch and guards, shell execution, history trimming/saving, config loading, HTTP retries, and render width/wrapping.

## Configuration

Everything lives in `config.json`:

| key | meaning |
|---|---|
| `base_url` / `api_key` / `model` | any OpenAI-compatible endpoint |
| `system_prompt` | the entire system prompt, no defaults layered on top |
| `system_prompt_file` | load the prompt from a text file instead (real newlines, no `\n` gymnastics) |
| `require_roll` | bounce any reply that did not call `roll`, up to two nudges |
| `temperature` / `max_tokens` | optional sampling knobs |
| `allow_dice` | expose the `roll` tool (default true) |
| `allow_commands` | expose the `run_command` tool (default false) |
| `command_timeout_seconds` | kill a command after N seconds (default 30) |
| `max_tool_rounds` | tool-execution rounds per turn (default 6) |
| `request_timeout_seconds` | HTTP request timeout, with retries for 429/5xx (default 300) |
| `max_history_chars` | trim old turns from the request once history exceeds this many bytes (default 120000, negative disables) |
| `shell` | `cmd`, `powershell` or `sh`; empty auto-detects (`cmd.exe` on Windows, `sh` elsewhere) |
| `history_file` | optional JSON transcript written on exit |
| `style` | `color` (framed, coloured) or `plain`; auto-plain when piped |
| `width` | frame width in columns, default 78 |

> **Warning:** `allow_commands` lets the model run arbitrary shell commands with your user's privileges. There is no sandbox or confirmation prompt, and any text pasted into the conversation can influence what it runs. Leave it off unless you understand the risk.

## Tools

- `roll` — dice notation: `1d20`, `2d6+3`, `4d6`, `d8-1`
- `run_command` — shell on the host, only if `allow_commands` is true

Shell one-liner for a d20, if you want it without the tool:

```
cmd:        set /a %RANDOM% % 20 + 1
powershell: 1..20 | Get-Random
```

## REPL commands

`/help`, `/clear`, `/exit`, `/quit`. History is written on exit, on end of input, and on Ctrl+C.

## License

MIT (see `LICENSE`)

This project was developed with AI-assisted tooling. All code was reviewed and tested by maintainers.