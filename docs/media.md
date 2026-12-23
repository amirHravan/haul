# Media downloads

[Haul documentation](README.md)

## Optional media

Install yt-dlp, FFmpeg and ffprobe on the daemon's PATH. Use `haul doctor` to
check availability. Direct HTTP(S) downloads still use aria2. Use **m** in
the queue and enter a page URL, then arrows and Enter to choose a format.
The CLI can preview available format IDs and import up to 100 playlist entries. Set `PAGE` to a video URL and `PLAYLIST_PAGE` to a playlist URL. Create the target Haul playlist before importing.

```sh
haul media "$PAGE"
haul add --engine yt-dlp "$PAGE" --height 720 --language en --container mkv
haul add --engine yt-dlp "$PAGE" --audio --container mp3
haul add --engine yt-dlp "$PAGE" --format "$FORMAT_ID"
haul add --engine yt-dlp "$PLAYLIST_PAGE" --media-playlist --playlist courses
```

### YouTube with Zen

Press **m**, then **Ctrl+Y** to enable Zen for this import. Paste the HTTPS YouTube playlist URL and press Enter. Confirm the entry count and select **Up to 720p with audio**, best quality, or audio only. Open a Haul playlist first to use its destination and concurrency. A YouTube watch link with a list parameter selects one video. Use the playlist page to import the whole list.

The CLI equivalent for a new course is

```sh
haul playlist create courses --parallel 1 --dir "$HOME/Downloads"
haul add --engine yt-dlp --zen --media-playlist --height 720 --playlist courses "$PLAYLIST_PAGE"
```

For a single video, preview with `haul media --zen "$PAGE"`. The height option sets a maximum. yt-dlp can fall back to a lower resolution. Playlist filenames start with their position.

To configure Zen, put the absolute path of a signed-in Zen profile directory on one line in `~/.config/haul/zen-profile` (mode 0600). Use the profile directory containing `cookies.sqlite`. Haul reads that file path at run time and passes the directory to yt-dlp by file descriptor. The queue stores the Zen choice. Haul does not export cookie values or store the profile path in jobs.

**Cookie access** is opt-in for HTTPS YouTube watch pages, playlists and youtu.be links. yt-dlp's Firefox reader can read all cookies in the profile's default container, including other sites. Use a dedicated Zen profile to isolate the account. Named containers are excluded. Sign in again in Zen if the session expires. Do not combine `--zen` and `--cookies`.

For YouTube, Haul prefers `~/.local/share/haul/youtube/bin/yt-dlp` when installed. It enables Node when available. Install a compatible yt-dlp with its JavaScript components in a private virtual environment using the following commands. The directories above follow XDG config and data overrides.

```sh
python3 -m venv ~/.local/share/haul/youtube
~/.local/share/haul/youtube/bin/python -m pip install --upgrade 'yt-dlp[default]'
```

### Media formats and authentication

Video defaults to MKV and also accepts MP4 or WebM. Audio defaults to MP3
and accepts M4A, Opus or FLAC. An exact format ID selects that stream alone.
For authenticated pages, set `HAUL_MEDIA_COOKIES` to a private Netscape
cookie file (mode 0600, up to 8 MiB) in the preview and daemon environments,
then add `--cookies`. The child receives an in-memory copy. Page URLs and
format choices are stored in the private queue. Shell arguments may be visible
to local processes.

Media jobs follow playlist concurrency and schedules. They require unlimited
global, playlist and file rates and do not use the direct-download network, checksum or signature
settings. Stop with **x**. Interrupted extraction or merging, including a
schedule closing, requires a confirmed **R** restart. This fetches the original
page again for fresh streams. Haul cannot safely resume across formats or
expired stream links. Only completed output with the requested stream type is
eligible for publication.

### Temporary media cleanup

Haul keeps partial media in private `.haul-media-ID-*` folders while a job
is unfinished. Once the final file passes verification, is published and
is saved as completed, Haul removes unchanged temporary streams recorded
for that job. It keeps the finished file and download history.

Press **,** then **c** to preview cleanup across completed media jobs.
Review the paths and estimated space, then press **y** to confirm or **Esc**
to cancel. The CLI equivalent is `haul cleanup` followed by
`haul cleanup --confirm CODE`. The latest preview is valid for five minutes
and can be used once. Preview size is the sum of file lengths. Actual disk
space released can differ.

Older attempts and abrupt shutdowns may leave folders without a recorded
identity. These require a manual preview after completion. Haul skips
changed outputs, unrecognized contents, links and missing destinations.
It checks file identities again at confirmation. Keep the job in history
until cleanup is finished so Haul can identify its destination.
