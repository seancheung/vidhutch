# VidHutch Launcher for Windows x64

## Set up this PC

1. Install mpv or VLC 3.x. Extract the Windows launcher ZIP, then start **VidHutchLauncher.exe**.
2. Select a language and pick the full local path to `mpv.exe`, `vlc.exe`, or both. Enter the VidHutch address you use in your browser, for example `http://192.168.1.10:8080`. To use the server in each playback link, enable **Full trust** and leave the address blank.
3. Select **Save & install**. This copies the launcher to `%LOCALAPPDATA%\Programs\VidHutch\VidHutchLauncher.exe` and registers `vidhutch://` for the current user under `HKCU\Software\Classes\vidhutch`. Administrator access is unnecessary.
4. Open a video or marker from the VidHutch web app and choose your player. Your browser may ask for permission. Approve only links you requested from your own server. The launcher exits once it has started the player.

To change settings, reopen the installed executable. To update, open the extracted new version and select **Save settings**. The per-user settings file is `%LOCALAPPDATA%\VidHutch\launcher.json`.

## Server trust

By default, the launcher contacts only the server saved on this PC. The first time you play a local, SMB or FTP file, **Trust & open** remembers that server for all its folders, including new folders and changed paths. **Use HTTP once** leaves trust unchanged. You can switch the saved address and later return to a previously approved server.

**Full trust** is off by default. When enabled, the launcher uses the HTTP or HTTPS origin in each playback link and skips its confirmation dialog. You can open videos from different servers without switching settings. Enter an address only to manage that server's folder overrides. Disabling this mode restores the previous approvals.

Any website that can invoke the launcher can specify a server in a link. With full trust enabled, that server can direct the player to local or network files without further confirmation. Windows or the player may supply saved credentials to a share. Your browser may still ask before opening an external application.

## Choose where videos come from

Select **Folders** to load the media folders attached to your server's libraries. Check the folder path when two names match. **Follow server** uses that folder's file, SMB or FTP prefix. With no prefix, it opens the original video over HTTP. **Always use HTTP** and **Custom prefix** override one folder on this computer. Use **Apply changes**, then save your settings.

Each choice belongs to the server and folder ID. Moving a folder to another library keeps its address, local override and marker positions. You can edit a disabled or unavailable folder's settings. To play its videos, first enable the folder in **Libraries** (`/libraries`) in the web app and restore access to its mount.

- For local playback, enter a folder on the player's PC, such as `file:///D:/My Videos`. For a video at `Clips/A #1.mkv`, the launcher passes `D:\My Videos\Clips\A #1.mkv` directly to mpv or VLC. Use forward slashes in the prefix and encode literal `#` and `%` as `%23` and `%25`. If the server uses the same Windows path, **Use local path** in the web app fills in the encoded address.
- For network playback, point the prefix at the selected media folder, for example `smb://fileserver/Movies` or `ftp://fileserver/Movies`. A video at `Clips/A #1.mkv` then opens over FTP at `ftp://fileserver/Movies/Clips/A%20%231.mkv`. Keep credentials out of the prefix. Standard SMB addresses use Windows UNC paths. Custom ports and IPv6 hosts use the player’s URI support.
- Only trust servers whose media folders you recognize. Plain FTP may transmit passwords in clear text.
- If a share fails to open or seek, use the web app's one-time HTTP option for the same marker or position. This overrides the address only for that request. The original start time stays in milliseconds until it is passed to the player.

## Troubleshooting and removal

If nothing opens, check your browser's external application prompt, reopen setup and save settings again. For a missing marker, refresh the video page. For a missing video, check the media mount and run a manual scan. If the configured player has moved, select its new location. A custom protocol cannot report whether a player successfully decoded the video.

To remove the protocol, select **Unregister links** and close setup. Delete the installed executable and the settings file if you no longer need them.

## Build from the repository

Run `pwsh -File ./launcher/build.ps1` on Windows with Go and PowerShell 7.4 or newer. For a tested ZIP, run `pwsh -File ./launcher/package.ps1 -Tag v1.2.3`. Outputs go into `launcher/dist`. Packaging tests the extracted executable without registering the protocol or launching a media player.
