# Command line and automation

[Haul documentation](README.md)

Run `haul help` for the complete command list. Set `URL` to a direct HTTP or HTTPS URL and use `haul list` to look up job IDs. The examples below are independent.

## Command line

```sh
haul playlist create courses --parallel 2 --dir ~/Downloads/courses
haul schedule --playlist courses --window 23:00-06:00 --days mon,tue,wed
haul add --playlist courses --file urls.txt
haul add --file -
haul add --sha256 "$SHA256" "$URL"
haul list
haul pause "$ID"
haul resume "$ID"
haul schedule "$ID" --at "2027-01-10 09:30"
haul schedule "$ID" --clear
haul playlist set courses --parallel 3
haul playlist retry courses
haul help
```

Use full IDs or unique prefixes, for example `haul pause "$ID1" "$ID2"`. An ambiguous prefix rejects the whole request before any changes. Multiple references to the same job count once. For file actions, Haul reports each target as applied, skipped or failed, then prints totals. Applied means the daemon accepted the change. Checkpointing and transfer work can still be in progress. Missing IDs fail individually and ineligible jobs are skipped. Either outcome gives a nonzero exit status. In the TUI, successful targets are unmarked and the rest stay marked for review.

Bulk import remains atomic. Invalid or duplicate URLs reject the whole import. `haul add --file -` reads from stdin until EOF.

### Automation and verification

`haul URL` works like `haul add URL`. Add `--wait` to wait for the new IDs.
Exit 0 means success, 1 a command error or partial action, and 2 a waited
download failed, stopped or disappeared. Paused jobs keep waiting.
`haul status --json`, `haul add URL --json --wait` and `haul pause ID --json`
emit IDs, job status and per-target results without raw job URLs.
Use `source <(haul completion bash)` or save the output of
`haul completion zsh` as `_haul` on fpath, or `haul completion fish` as
`~/.config/fish/completions/haul.fish`.

For a single URL, add `--signature FILE --signer FULL_FINGERPRINT` and
optionally `--sha256 HEX`. Authenticate the expected signing or primary key
fingerprint independently, then import that public key into the daemon user's
GPG keyring. Haul stores the detached signature (up to 64 KiB) and checks
it before publication. A valid signature proves possession of the signing
key. Trust in that key comes from your fingerprint check.

See also [bandwidth commands](settings.md#bandwidth), [media imports](media.md), [temporary cleanup](media.md#temporary-media-cleanup) and [recovery](recovery.md).
