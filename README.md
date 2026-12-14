# kep-sync-buddy

![How kep-sync-buddy works](docs/overview.svg)

Compares what a KEP and the user docs say with what the Kubernetes code does,
and reports where they disagree. It reads local checkouts, calls a model once
or twice per KEP, checks every quote the model returns against the cited file,
and writes one Markdown report per KEP plus `findings.json`. It never posts
anything and never runs a git write.

## Build

Needs Go 1.25 or newer.

```sh
go test ./...
go build -o kep-sync-buddy ./cmd/kep-sync-buddy
```

## Try it offline

This uses the fixtures in `testdata/`. It needs no network and no credentials.

```sh
./kep-sync-buddy align --enhancements testdata/enhancements --kk testdata/kk \
  --website testdata/website --kep 6276 --phase code-freeze \
  --prs testdata/prs.json --map-dir /tmp/ksb-maps --out /tmp/ksb-out --dry-run
```

It prints the files that would be sent and a token estimate.

## Run on a real KEP

Set the three checkout paths first. The kubernetes/kubernetes checkout should
be at the commit to compare.

```sh
ENH=~/go/src/k8s.io/enhancements
KK=~/go/src/k8s.io/kubernetes
WEB=~/go/src/k8s.io/website

export GITHUB_TOKEN=...        # optional, raises the GitHub rate limit
export ANTHROPIC_API_KEY=...   # or run `ant auth login`

# 1. Dry run. Finds the PRs, lists the files, estimates tokens. No model call.
./kep-sync-buddy align --enhancements $ENH --kk $KK --website $WEB \
  --kep 6276 --phase code-freeze --github --out out --dry-run

# 2. Real run. The same command without --dry-run.
./kep-sync-buddy align --enhancements $ENH --kk $KK --website $WEB \
  --kep 6276 --phase code-freeze --github --out out

# 3. Run step 2 again. It should report nothing new.
```

| Output | Where |
|---|---|
| One row per KEP, for routing a release run | `out/summary.md` |
| Report for the KEP author, a findings table with the quotes collapsed below it | `out/kep-<n>.md` |
| All findings, and the count of rejected quotes | `out/findings.json` |
| Knowledge map | `drift.yaml` beside the KEP in the enhancements checkout |

A release run covers every tracked KEP of a milestone.

```sh
./kep-sync-buddy align --enhancements $ENH --kk $KK --website $WEB \
  --milestone v1.38 --phase docs-freeze --github \
  --base v1.37.0 --head HEAD --out out
```

## Flags

| Flag | Meaning |
|---|---|
| `--enhancements`, `--kk`, `--out` | Required. The two checkouts and the report directory |
| `--website` | The kubernetes/website checkout, read by `--phase docs-freeze` |
| `--kep` or `--milestone` | Exactly one. A KEP list such as `6276,5547`, or the KEPs tracked for a release. With `--github` that is the enhancement issues carrying the milestone and the `--tracked-label` label (default `lead-opted-in`). Without it, `latest-milestone` in `kep.yaml` |
| `--phase` | Required. `kep-freeze`, `code-freeze` or `docs-freeze` |
| `--github` | Find merged kubernetes/kubernetes PRs through the GitHub API, by the KEP link in the PR description |
| `--prs FILE` | Read the PRs from a JSON file instead, for offline runs. See `testdata/prs.json` for the shape |
| `--base`, `--head` | Add a `git diff` of the code surface to the request |
| `--map-dir` | Keep maps in one directory as `kep-<n>.yaml`, for runs that must not write into the enhancements checkout |
| `--model` | Defaults to `claude-opus-5-5` |
| `--dry-run` | List what would be sent and estimate tokens, without calling the model |
| `--max-file-bytes`, `--max-total-bytes` | Input caps. Anything cut or left out is listed in the report |

With neither `--github` nor `--prs`, the code surface is only what the
knowledge map already holds. On a first run that means the KEP text alone.

Exit codes are 0 for success, 1 for a runtime error and 2 for a usage error.

## Dismissing a finding

Set `dismissed: true` and a `dismissed_reason` on its entry in the KEP's
`drift.yaml`. Later runs keep both and stop reporting it.

## Status

The tests run against synthetic fixtures with a fake model client and a local
stand-in for GitHub. Three paths are not covered by tests and have not been
run end to end.

- the live Claude API call in `internal/llm/anthropic.go`
- loading a PR and its file list from GitHub in `internal/prlink/github.go`
- `git diff` between two real refs
