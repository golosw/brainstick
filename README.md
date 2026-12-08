# 🧠 BrainStick — your private AI on a USB stick

**Plug in. Double-click. Chat.** BrainStick is a single, dependency-free Windows launcher that turns any USB drive into a fully offline AI assistant powered by [llama.cpp](https://github.com/ggml-org/llama.cpp) and NVIDIA's Nemotron 3.5 Bolt model. Nothing gets installed on the PC, no admin rights, no Python, no cloud.

[Español](README.es.md)

[![build](https://github.com/golosw/brainstick/actions/workflows/build.yml/badge.svg)](https://github.com/golosw/brainstick/actions/workflows/build.yml)
![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8)
![Platform](https://img.shields.io/badge/platform-Windows%20x64-blue)
![License](https://img.shields.io/badge/license-MIT-green)

## Why BrainStick

- **Truly portable** — everything (engine, model, config, logs) lives next to the exe on the stick. Carry your AI from PC to PC.
- **Zero install** — one 7 MB static binary (`CGO_ENABLED=0`). No runtimes, no DLL hunting, no administrator prompt.
- **GPU when available, CPU always** — detects an NVIDIA driver ≥ 551 via `nvidia-smi` and uses CUDA 12.4 (runtime bundled, no CUDA Toolkit needed). Without one, it tries the Vulkan engine (AMD, Intel and integrated GPUs, using the graphics driver already installed): `llama-server --list-devices` must see a GPU, and if the server still fails to start on it, BrainStick restarts on the CPU engine in the same session. Engines are kept, so the same stick works everywhere without re-downloading.
- **A model that fits the machine** — on every start a menu offers three pinned, SHA-256-verified GGUF models and recommends one from RAM, NVIDIA VRAM and free space: `ligero` (Ministral 3 3B, 2.15 GB, for 8 GB PCs and 8 GB sticks), `normal` (Nemotron 3.5 Bolt E4B, 6.18 GB, the default) or `grande` (Qwen3.6 35B-A3B MoE, 20.5 GB, for a 12 GB GPU with 32 GB of RAM, or a 16 GB GPU). Models accumulate on the stick: if the one recommended for this PC is missing, Enter starts the best one already on the USB and downloads the recommended one in the background while you chat (paused and resumed if you quit), ready for the next start. Set `elegir_modelo` to `fijo` to skip the menu.
- **Smart context size** — picks 4096 / 8192 / 16384 tokens from available VRAM/RAM at every start.
- **Safe by default** — the server listens only on `127.0.0.1`, CORS restricted to `localhost`, every download is SHA-256 verified, zip extraction is path-traversal safe, engine installs are atomic.
- **Resumable** — interrupted downloads continue where they stopped.

## Quick start

1. Download `BrainStick.exe` from [Releases](https://github.com/golosw/brainstick/releases) and copy it (plus `LEEME.txt` if you like) to a USB drive formatted as **exFAT** (models are 2.15–20.5 GB; the default one is 6.18 GB — too big for FAT32).
2. Double-click `BrainStick.exe` and pick a model (Enter = recommended). The first run downloads the engine (24 MiB CPU, 37 MiB Vulkan, ~727 MiB with CUDA; a PC without NVIDIA downloads Vulkan and, only if it fails, CPU) and the chosen model into `data\`.
3. Your browser opens the chat at `http://127.0.0.1:<port>`.
4. Press **Enter** in the console window to stop the server, then remove the stick.

Next runs skip the download and go straight to the chat.

**Linux:** download `BrainStick-linux-x64` from Releases, run `chmod +x BrainStick-linux-x64` and launch it from a terminal. The engine is downloaded automatically (`ubuntu-x64` CPU or `ubuntu-vulkan-x64`, `.tar.gz`); with `modo_gpu` `auto` it tries Vulkan first and falls back to CPU if the GPU is rejected. CUDA and the NVIDIA detection only exist on Windows. Auto-update on Linux looks for the `BrainStick-linux-x64` asset but has not been run against a real release.

> Windows SmartScreen may warn about an unsigned exe: *More info → Run anyway*.

## Requirements

| | Minimum |
|---|---|
| OS | Windows 10/11 x64 |
| Free space on the stick | 2.9 GB (`ligero`), 7 GB (`normal`) or 22 GB (`grande`, needs a 32 GB stick), exFAT |
| RAM | 8 GB (16 GB recommended) |
| GPU (optional) | NVIDIA with driver ≥ 551.61, or any GPU with a Vulkan driver (AMD, Intel) |

Measured on real Windows PCs:

| Hardware | Engine | Speed |
|---|---|---|
| Intel Core i3 · 32 GB RAM · RTX 3060 12 GB | CUDA 12.4 | **~99 tokens/s** |
| CPU only, 4 threads | CPU | ~10.5 tokens/s |

More machines: [`docs/equipos/`](docs/equipos/). From the second launch BrainStick offers, at exit, to write an anonymous report of your machine and session speed (`data\informe-<date>.md`, no computer name, user, paths or IP) that you can contribute by pull request or issue; nothing is sent automatically.

## Configuration

`data\config.json` is created on first run (see [`config.example.json`](config.example.json)). Useful keys:

| Key | Default | Meaning |
|---|---|---|
| `elegir_modelo` | `inicio` | `inicio`: model menu on every start, based on this PC and on what the USB already holds. `fijo`: always use `modelo` |
| `modelo` | *(empty: menu)* | Last model used: `ligero`, `normal`, `grande`, or `personalizado` to use `model_url`/`model_sha256`/`model_min_gb` as written (no menu). Switching downloads the new one; the old file stays in `data\models` (the console says so) |
| `modo_gpu` | `auto` | `auto` (CUDA → Vulkan → CPU), `vulkan` (skip CUDA) or `cpu` |
| `contexto_auto` | `true` | Size context from VRAM/RAM; set `false` and `contexto` to force a value |
| `contexto_max_auto` | `0` (= 131072) | Cap for auto context on models with a measured KV cache (large model) |
| `llama_tag` | `b12843` | Pinned llama.cpp release |
| `model_url` / `model_sha256` | set by `modelo` | With `modelo=personalizado`, any GGUF; empty hash = the one computed on first download is recorded |
| `puerto_inicial` | `8080` | First port tried; the next free one is used |
| `red` | `"preguntar"` | `"preguntar"` = ask at start (10 s countdown, no answer = local only). `"local"` = only 127.0.0.1. `"lan"` = listen on all interfaces, same single port (OpenAI + Anthropic + native APIs), API key required (the local web UI then asks for it) |
| `api_key` | `""` | Key for `lan` mode; empty = generated and saved here on first start. Send as `Authorization: Bearer` or `x-api-key` |
| `idioma` | `auto` | Console language: `auto` (Windows UI language), `es` or `en`; anything else falls back to Spanish |
| `auto_update` | `preguntar` | At startup, check the latest BrainStick release: `preguntar` (ask), `auto` (update without asking) or `off` |
| `update_api` | GitHub `releases/latest` of this repo | Where to look for new versions |
| `recordar_colaboracion` | `true` | Offer the anonymous hardware report at exit (answering `x` sets it to `false`) |

Environment variables: `BRAINSTICK_BASE` (data folder), `BRAINSTICK_NO_PAUSE`, `BRAINSTICK_ERROR_LOG`, `BRAINSTICK_DOWNLOADS`, `BRAINSTICK_LANG` (`es`/`en`, overrides `idioma`). `diag` and `selftest` output stays in Spanish.

### Updates

At startup BrainStick asks GitHub for its latest release (10 s timeout). If it is newer, it asks before updating (`auto_update`), downloads `BrainStick.exe`, checks it against the release's `SHA256SUMS.txt` (a mismatch discards it), keeps the current exe as `BrainStick.old.exe` and restarts itself. The old exe is deleted the next time the new version starts the server normally; until then you can roll back by renaming `BrainStick.old.exe` to `BrainStick.exe`. With no internet or on any error it warns and carries on with the current version.

### Performance log

While the server runs, the console shows one line per reply (tokens, tk/s, prompt speed, context used) and warns when the server caps the context, when a chat fills 90 % of it, or when a request exceeds it (with the chosen context and why). On exit it prints a session summary (replies, average tk/s, context errors, engine, CPU, RAM, GPU). `data\logs\server.log` is capped at 20 MiB per session; the previous session is kept as `server.prev.log`.

## Diagnostics

```
BrainStick.exe diag       # environment, GPU, engines, model, release check (no model download)
BrainStick.exe selftest   # offline self-tests: config, ports, SHA-256, asset choice, local download
BrainStick.exe validar-informes docs/equipos   # check hardware reports (used by CI)
```

Output of `go build -o bs . && ./bs selftest` on Linux from this repo: `selftest resultado=43/43 exit=0`.
The last failure is also written to `brainstick-error.log` in your Downloads folder.

## Build from source

Go cross-compiles, no Windows machine needed:

```
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o BrainStick.exe .
```

For a local test binary: `go build -o brainstick . && ./brainstick selftest`.
Add `-X main.version=vX.Y.Z` to `-ldflags` to embed a version (`BrainStick.exe version` prints it; `dev` otherwise).

### Releases

Pushing a tag `vX.Y.Z` runs [`release.yml`](.github/workflows/release.yml): vet, self-test, build the exe with that version embedded, write `SHA256SUMS.txt` and publish both as a GitHub Release.

```
git tag v0.2.0 && git push origin v0.2.0
```

## Limitations

- Windows x64 only for the end-user flow (the code builds and self-tests on Linux).
- No driver installation: CUDA needs an NVIDIA driver already present, Vulkan a GPU driver with Vulkan support; otherwise CPU is used.
- Vulkan has only been checked on Linux with an Intel HD 4400 (Haswell), where llama.cpp rejects the GPU (`Unsupported device`) and BrainStick falls back to CPU. A working AMD/Intel GPU on Windows is untested.
- CUDA verified on an RTX 3060 12 GB; other NVIDIA GPUs are expected to work but are untested.
- The exe is not code-signed.

## Credits

[llama.cpp](https://github.com/ggml-org/llama.cpp) (MIT) for the engine and web UI · NVIDIA Nemotron (OpenMDW 1.1) and Mistral Ministral 3 and Qwen3.6 (Apache-2.0) for the models (downloaded from Hugging Face under their own licenses — read them before use). BrainStick is not affiliated with NVIDIA or the llama.cpp project.

## License

[MIT](LICENSE)
