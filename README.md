# VidHutch

[VidHutch](https://github.com/seancheung/vidhutch) turns your video folders into a self-hosted library you can search and watch in a browser. It stores metadata and thumbnails separately and leaves your original files untouched.

## Features

- **Organize** videos across libraries. Extract titles and tags from filenames or edit them by hand.
- **Find** videos by title, path, tag or marker. Browse a thumbnail grid or compact list, and save frequently used filters as smart collections.
- **Browse markers** across videos and open a timestamp in the browser, mpv or VLC.
- **Maintain** your library by merging tags, relinking moved videos in bulk and checking for duplicate files.
- **Preview** videos with thumbnail grids, uploaded images or frames captured during playback. Add timestamped markers with optional thumbnails.
- **Watch** with direct playback or HLS transcoding. Switch resolution during playback or open the original in mpv or VLC.
- **Track** scans, thumbnail generation and bulk title and tag extraction in the task queue.

## Work with a large library

On **Home**, open **Advanced filters** to narrow results by duration, file size, date added, orientation, codec, availability status, thumbnail, edited title or tags. Include all or any selected tags and exclude others by exact name. Choose **Smart collections → Save as smart collection** to save the search, filters and sort order on the server. Matching videos appear automatically. Changes to the filters are temporary until you choose **Update saved filters**.

In **List view** on Home, check individual videos, Shift-click a checkbox to select a range, or use **Select page** to select up to 60 videos. The toolbar lets you add or remove tags and mark or unmark favorites. Other tags stay intact. Changing the page, filters, sort order or view clears the selection.

Open **Tags** to merge one tag into another. Review the overlap and resulting video count before confirming. Renaming or merging a tag also updates exact tag filters in smart collections. Free-text searches keep their original wording.

After moving files, scan both the old and new locations. In **Libraries**, open the library menu and choose **Relink in bulk**. Check both paths for each proposed match. Only one-to-one matches within the same library are eligible, based on byte size, duration and resolution when known. Those properties alone cannot prove that two files have the same content. Confirmation preserves the old video ID and combines tags, favorites and markers. Resolve ambiguous matches individually.

**Duplicates** groups files by byte size. Verify a group or page to compare SHA-256 hashes. This reads the complete files one at a time and can take a while on network storage. Results are temporary and you can cancel verification. Differently encoded copies of the same footage will generally have different hashes. VidHutch leaves the original files in place.

## Deploy with Docker

Choose a Linux amd64 image from GitHub Container Registry. Both images support CPU transcoding.

| Image tag | Base | Hardware encoders in automatic selection order |
| --- | --- | --- |
| `latest` | Debian | Intel QSV → VAAPI → NVIDIA NVENC |
| `latest-alpine` | Alpine 3.22 | Intel QSV → VAAPI |

To pin a version, use a release tag such as `v1.2.3` or `v1.2.3-alpine`. Save the following as `compose.yaml` and replace `/srv/videos` with the absolute path to your video folder.

```yaml
services:
  vidhutch:
    image: ghcr.io/seancheung/vidhutch:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      VIDHUTCH_MEDIA: /media/videos
    volumes:
      - /srv/videos:/media/videos:ro
      - data:/data
      - cache:/cache

volumes:
  data:
  cache:
```

**Network access** is local by default. To use VidHutch from other devices, replace `127.0.0.1` with the host’s private IP address. Keep access limited to a trusted network. Anyone who can reach the service can read the originals and edit the library.

If an HTTPS reverse proxy forwards requests over HTTP, preserve the browser’s `Sec-Fetch-Site` header. For clients that omit it, forward the original `Host` (including any nonstandard port) and set `X-Forwarded-Proto` to `https` at the proxy.

Run these commands in the same directory to start or update VidHutch.

```sh
docker compose pull
docker compose up -d
```

Open [Libraries](http://127.0.0.1:8080/libraries), add a library with at least one folder, then choose **Scan**. Docker keeps the database, covers and thumbnails in the `data` volume and temporary playback files in `cache`.

### Hardware acceleration

Save the [Intel](compose.intel.yaml) or [NVIDIA](compose.nvidia.yaml) Compose file alongside `compose.yaml`. Use the same pair of files when updating VidHutch.

**Intel QSV and VAAPI** work with both images. Run `ls -ln /dev/dri` on the Docker host and find the Intel render device. In `.env` next to `compose.yaml`, set `RENDER_DEVICE` to its filename and `RENDER_GID` to its numeric group ID (the fourth column). Replace both example values with yours.

```dotenv
RENDER_DEVICE=renderD128
RENDER_GID=937
```

The Intel Compose file maps the selected device to `/dev/dri/renderD128` inside the container. Both images use the bundled Intel media driver by default (`LIBVA_DRIVER_NAME=iHD`).

```sh
docker compose -f compose.yaml -f compose.intel.yaml up -d
```

**NVIDIA NVENC** requires the Debian image. Install the NVIDIA driver and NVIDIA Container Toolkit on the host.

```sh
docker compose -f compose.yaml -f compose.nvidia.yaml up -d
```

Open **Settings → Test encoders** to verify hardware acceleration.

## Use the Windows launcher for mpv or VLC

The optional Windows x64 launcher can start playback from the beginning, the current browser position or a marker.

1. Install mpv or VLC on the playback PC. Download the launcher ZIP from the matching [GitHub release](https://github.com/seancheung/vidhutch/releases) and extract it.
2. Run `VidHutchLauncher.exe`, enter the server address you use in your browser and select `mpv.exe` or `vlc.exe`. Choose **Save & install** to register `vidhutch://` for your Windows account.
3. In VidHutch, choose **Open externally** on a video or marker and allow the browser to launch the player.

Playback uses HTTP by default. If the PC can access the files directly, configure a folder prefix such as `file:///D:/Videos`, `smb://fileserver/Movies` or `ftp://fileserver/Movies`. See the [launcher guide](launcher/README.md) for server trust and per-folder overrides.

## Local development

Install Go 1.26+, Node.js 22.12+ and npm. Put `ffmpeg` and `ffprobe` on your `PATH`. Run both servers from the repository root in separate terminals.

Start the **Go API** with the absolute path to your videos. Separate multiple paths with `:` on Linux or `;` on Windows.

```sh
go run ./cmd/vidhutch -media "/path/to/videos"
```

Start the **React UI** in the second terminal. Vite serves [localhost:5173](http://localhost:5173/) and proxies `/api` to `127.0.0.1:8080`.

```sh
npm ci --prefix web
npm run dev --prefix web
```

To **test and build** a standalone server, build the frontend first so Go embeds the current UI.

```sh
npm test --prefix web
go test ./...
npm run build --prefix web
go build -o bin/vidhutch ./cmd/vidhutch
```

On Windows, use `bin/vidhutch.exe` for the server output. To build the launcher, run `pwsh -File ./launcher/build.ps1` in PowerShell 7.4+. The executable is written to `launcher/dist/VidHutchLauncher.exe`.

For the browser tests, install Google Chrome, run `npm ci --prefix tests` and build the standalone server as above. Run `node tests/browser.cjs` for direct playback. Set `TEST_HLS=1` and run it again for HLS. Each run starts a separate server with temporary media and a test database, using loopback port 18769 for direct playback and 18770 for HLS.
