# ChatDnD

Minimal self-contained chat bot: one binary, one JSON config, no built-in persona.

Supplied Prompt: Chatbot must roll d20 against your stats and only answers helpfully on failure.

![ChatDnD screenshot](media/screenshot.jpg)


## Build (Windows)

```
go build -o ChatDnD.exe .
```

## Run

```
copy config.example.json config.json
ChatDnD.exe
```

`config.json` is looked up next to the executable, or pass `-config path\to\config.json`.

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
| `max_tool_rounds` | tool-call loop limit (default 6) |
| `shell` | `cmd`, `powershell` or `sh`; auto-detected if empty |
| `history_file` | optional JSON transcript written on exit |
| `style` | `color` (framed, coloured) or `plain`; auto-plain when piped |
| `width` | frame width in columns, default 78 |

## Tools

- `roll` — dice notation: `1d20`, `2d6+3`, `4d6`, `d8-1`
- `run_command` — shell on the host, only if `allow_commands` is true

Shell one-liner for a d20, if you want it without the tool:

```
cmd:        set /a %RANDOM% % 20 + 1
powershell: 1..20 | Get-Random
```

## REPL commands

`/help`, `/clear`, `/exit`.

## License

MIT (see `LICENSE`)

This project was developed with AI-assisted tooling. All code was reviewed and tested by maintainers.