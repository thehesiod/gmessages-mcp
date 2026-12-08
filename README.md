# gmessages-mcp

Local MCP server + CLI for **Google Messages** (SMS/MMS/RCS through your paired Android phone) and **Google Fi** call history and voicemail.

One Go daemon serves Streamable HTTP MCP at `http://127.0.0.1:8766/mcp`. Messages uses [libgm](https://github.com/mautrix/gmessages) (AGPL); Fi talks to the same JSON API the `messages.google.com/fiwebcalls` page uses.

## Tools

|Tool|What it does|
|-|-|
|`check_auth_status`|cookies saved, Messages paired/connected, Fi reachable|
|`save_session_from_browser`|copy Google cookies from the sign-in Chromium|
|`pair_messages`|Google-account pairing; returns an emoji to tap on the phone|
|`list_conversations`|inbox (or `archived`) with participants and last message|
|`list_messages`|messages in a conversation, newest first, paged|
|`send_message`|send text to a conversation or E.164 number|
|`list_calls`|Fi call history with contact names (direction, duration; no answered/missed flag)|
|`list_voicemails`|Fi voicemails with contact name, transcript and new/heard status|
|`get_voicemail`|one voicemail by id|
|`download_voicemail_audio`|save to `~/.gmessages-mcp/voicemail/<id>.wav` (16-bit PCM, plays anywhere) or `.mp3` (Google 8 kHz MPEG-2.5; many players show 0 s)|
|`transcribe_voicemail`|transcribe with local Whisper (cached; shows as `local_transcript`)|
|`analyze_voicemail_audio`|seconds of audible sound + dBFS levels, to prove a voicemail is empty before deleting it|
|`mark_voicemails_heard`|mark voicemails heard|
|`delete_voicemail`|permanently delete a voicemail or call entry|

## Setup

```powershell
go build -o bin/gmessages-mcp.exe ./cmd/gmessages-mcp
bin/gmessages-mcp.exe auth-browser   # sign in to Google Fi in the window that opens
bin/gmessages-mcp.exe save-cookies   # then close the sign-in window
bin/gmessages-mcp.exe serve          # or the "Google Messages MCP" scheduled task
bin/gmessages-mcp.exe call pair_messages   # tap the emoji on the phone
```

Register the daemon with Claude Code so it fetches the bearer token from the keyring on each connection
(`~/.claude.json`, under `mcpServers`):

```json
"gmessages": {
  "type": "http",
  "url": "http://127.0.0.1:8766/mcp",
  "headersHelper": "C:/path/to/bin/gmessages-mcp.exe token"
}
```

CLI: `gmessages-mcp call <tool> '{"arg":"value"}'` calls a tool on the running daemon.

Local transcription needs [whisper.cpp](https://github.com/ggml-org/whisper.cpp)'s `whisper-server` on `127.0.0.1:9000` with `--inference-path /v1/audio/transcriptions` (override with `serve -transcribe-url`; non-loopback URLs are refused). A CPU build (b5907) with `ggml-large-v3-turbo-q5_0.bin` run from a Windows scheduled task works well. Transcripts are cached in `~/.gmessages-mcp/transcripts/`.

Secrets (Google cookies, Messages pairing keys, and the daemon's MCP bearer token) live only in Windows Credential Manager under `gmessages-mcp`.

`/mcp` requires `Authorization: Bearer <token>` (created on first `serve`, printed by `gmessages-mcp token`) and rejects non-loopback `Host` and cross-site `Origin` headers, so neither a web page (DNS rebinding) nor another local program can send messages or delete voicemail. `serve -addr` only accepts loopback addresses. Logs: `~/.gmessages-mcp/gmessages-mcp.log`.
