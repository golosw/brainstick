# Contributing

Thanks for helping! Keep it simple:

1. Open an issue first for anything bigger than a small fix.
2. Standard library only — BrainStick must stay a single static binary.
3. Before a PR: `go vet ./...`, `GOOS=windows go vet ./...` and `go build -o brainstick . && ./brainstick selftest` (must end with `exit=0`).
4. Add a `selftest` case for new logic when possible.
