# gmessages-mcp — agent notes

Go 1.26, module `github.com/thehesiod/gmessages-mcp`. Build: `go build -o bin/gmessages-mcp.exe ./cmd/gmessages-mcp`. Daemon runs from scheduled task **Google Messages MCP** (conhost --headless, restart on failure); stop it with `taskkill /F /IM gmessages-mcp.exe` before rebuilding, then `Start-ScheduledTask 'Google Messages MCP'`.

## Layout

- `cmd/gmessages-mcp` — `serve`, `call`, `auth-browser`, `save-cookies`, `fi-raw` (discovery: POST raw MessageStore fields)
- `internal/session` — libgm `AuthData` JSON in the keyring, chunked (2000 B/entry; Credential Manager blob limit 2560)
- `internal/browser` — sign-in Chromium (CDP 9230, profile `~/.gmessages-mcp/chrome-profiles/default`), cookies via `Storage.getCookies`
- `internal/gm` — libgm wrapper (pairing, list, send)
- `internal/fi` — Fi MessageStore client + record parsing
- `internal/server` — MCP tools

## Auth gotchas

- Cookies must match domain exactly. `OSID` must be the **messages.google.com** one; accounts.google.com also sets an OSID and libgm's `/web/config` returns 401 with it. The sign-in browser must have opened `messages.google.com/web/...` once to get it.
- Close the sign-in browser after saving: a live session keeps rotating cookies.
- Fi requests rotate cookies too; `OnCookiesChanged` re-saves the session.
- `gm.RunCookieRotation` posts to `accounts.google.com/RotateCookies` every 10 min (as browsers do) and re-saves on change; without it the short-lived `__Secure-*PSIDTS` dies minutes after the sign-in browser closes. Ported from the OpenMessage fork (held a session 40+ min vs 2–6). Won't help a device-bound (Chrome DBSC) session; sign in via the CDP Chromium or a Firefox private window.
- `list_conversations` drops spam/blocked/deleted threads and anything whose status doesn't match the requested folder (`gm.filterFolder`).

## Local transcription

`internal/transcribe` POSTs a WAV (decoded from PCMU) as multipart `file` + `response_format=json` to whisper-server and caches `{text, created_at}` per voicemail id in `~/.gmessages-mcp/transcripts/`. Google transcripts are read-only (no write RPC in MessageStore). Gotcha: starting whisper-server from Git Bash rewrites `--inference-path /v1/...` to `C:/Program Files/Git/v1/...` (every request then 404s as "File Not Found"); use `MSYS_NO_PATHCONV=1` or the scheduled task. CPU speed is about 1x realtime on the 5800X. Whisper hallucinates "Thank you." on silence; the task runs with `--vad -vm modelsggml-silero-v5.1.2.bin -sns`, which turns those into empty text (a 0.4 s blip can still come out as "Thank you.").

## Fi API (discovered from fiwebcalls page traffic)

`POST https://jibemessagestore.clients6.google.com/$rpc/google.communications.jibemessagestore.v1.MessageStore/<Method>`
Content-Type `application/json+protobuf`; headers `X-Goog-Api-Key: AIzaSyC0N9tgNiKIXmX5oAxpHCO2J2-q_lYEqgM` (page's public key), `X-Goog-AuthUser: 0`, `X-User-Agent: grpc-web-javascript/0.1`, cookies + `SAPISIDHASH` for origin messages.google.com. Every body ends with `{"999":[["PROJECT_FI","US"],"<uuid>"]}`.

|Method|Body (before extension)|Notes|
|-|-|-|
|ListObjects|`[null,null,null,[kinds],null,pageSize,pageToken,null,1,null,"message_content.message_time desc"]`|kinds: 3 voicemail, 6 call. Resp `[[objects],nextToken,total]`|
|GetObject|`[id,2]`|single object|
|BatchUpdateObjectsFlags|`[null,[[null,[1]]],[ids]]`|sets status 1 (heard)|
|GetFile|`[fileId,2]`|file_view 2 → base64 content at index 9 (views 1/3 metadata only). File ids are the attachment `[0]`s|
|DeleteObject|`[id]`|verified 2026-12-05; GetObject 404s afterwards|

Object: `[0]` id; `[3]` = `[[sec,nanos], kind, direction(1 in/2 out), [from,1], [[to,1]], _,_,_,_, [durSec,nanos]]`; `[4]` = `[null,[status]]`; `[6][1]` attachments: PCMU, mp3 (`/blobstore/...` path, download method unknown — maybe GetFile), and `audio/transcript` with `[9]=[type,[conf,[[word,_,_,conf]...]]]`.
Status: voicemail 1 heard / 3 new; calls 3 outgoing, 6/7 incoming - 6/7 do NOT mean answered/missed (checked vs phone call log 2026-12-05: answered+missed both 6, a missed call 7); the store has no answered flag.

Contact names: `POST people-pa.clients6.google.com/$rpc/google.internal.people.v2.InternalPeopleService/ListPeopleByKnownId`, key `AIzaSyDlD2PrJA3F3mZr6gJcMf32TGd6FEUjE9U`, same cookies/SAPISIDHASH, no extension. Body `[[numbers],3,2,null,[null,null,null,["nova-voice-web"]],[[[fields]],null,[2]],null×11,[1]]`. Resp `[[[number,[personId]]], [[personId,[personId,meta,[[fieldMeta,displayName,...]],...]]]]`.

Empty voicemails: no-transcript voicemails checked 2026-12-05 had PCMU content that was entirely 0xFF (mu-law zero = digital silence) and a 48-byte transcript attachment. `analyze_voicemail_audio` reports these as sound_sec 0 / -120 dBFS; speech voicemails were ~-10 dBFS loudest frame.
