# Camera Vision for TECHO5 — experimental 0.1.0

A standalone, unprivileged Go add-on for TECHO5 Shows, using the new **assistant1** capability (native Direct and Realtime Voice) and the existing screen API. No Home Assistant dependency; no fixed wake word or sentence automation. Only the device's own assistant decides which of the declared tools to call. It does not get microphone audio or transcripts.

## User experience and current scope

- Ask to open the internal camera or a configured named external camera. The add-on opens a full-screen TECHO5 page with a local, continuously refreshed image (currently about 1 frame per second). Position an object without sending it to the AI. Switch cameras by voice or the on-screen buttons.
- Ask a visual question in your own words (identify an object, read a label, count items, explain a part, search for what it might be, etc.). A new still is obtained only then, normalized to JPEG and sent together with the question to the model you configured. The text response is returned **inside the native assistant conversation** via `command.reply`. No separate speech notification. If a web search is necessary, the assistant must follow TECHO5's own tool safety policy (it may require a separate turn; the add-on does not provide web search).
- Ask a new visual question or ask to compare with the last successful image; a comparison sends two images (previous, current). Switch camera without losing the previous successful image during the same active session.
- Cancel with the native voice command, the on-screen Close/× or back gesture, mute, or a canceled/error turn. On screen hide/preemption the session also closes conservatively. Five-minute maximum per camera activation; the add-on never reopens itself in the background. Setup edits, disconnection, stopping the add-on and restart also end the session.
- A JPEG/MJPEG endpoint may be the Show's built-in camera, a printer, security camera, doorbell, or an external camera served via a LAN NVR/go2rtc snapshot endpoint. The first prototype provides two separately named external camera slots (TECHO5 settings-field limits). Raw RTSP/HLS/WebRTC decoding and smooth video are **not implemented**; a camera bridge exposing JPEG/MJPEG is needed for those streams. The view is a frame-refresh preview, not full-motion video.

## What still depends on TECHO5

The native assistant capability is in upstream main, not necessarily in a released firmware. The add-on **does not extend the voice session itself**; the proposed longer, user-started listening window is not yet available. With a normal new wake-word turn a page may be temporarily hidden, which this prototype treats as cancellation for privacy. Therefore truly uninterrupted positioning and follow-up conversation cannot be promised yet. Once the upstream listening interface is documented, implement it as a bounded opt-in capability and verify on the Show.

In Realtime Voice TECHO5 waits 10 seconds, then allows up to 60 additional seconds in the background; a late response is delivered with the next spoken turn in the same conversation. Direct Voice waits up to 30 seconds. The add-on has a 64-second maximum task timeout and the device can refuse late results. Assistant output is limited by the daemon to roughly 4 KB. The add-on does not replace the device's normal voice or rendering behavior.

## Configuration

1. Install only on a compatible TECHO5 firmware with assistant1, screen1, page1, device1 and voice1. Enable the add-on and explicitly allow its assistant commands in the setup page. No root and no inbound ports.
2. In Cameras, configure a dedicated password and enable Camera web access. The add-on defaults to `http://127.0.0.1:8181/camera.jpg`, user `camera`; enter the camera password in its secret field. If the device does not listen on loopback use its private LAN IP as the internal URL. The device's own shutter, mute, camera password and camera indicators remain in force. We have not yet verified the endpoint on an actual Show 8.
3. Optionally enter up to two named external LAN camera JPEG/MJPEG URLs. Digest authentication is supported; Basic authentication is accepted only over HTTPS. For RTSP streams an independent local go2rtc or NVR JPEG endpoint can be configured. No camera URLs are accepted from the AI; only owner-configured names. For privacy, camera connections stay on the LAN, Tailscale private address range or (only internal camera) loopback. HTTP camera pictures are unencrypted on the LAN.
4. Configure one of the model adapters. These are separate credentials and endpoints, not silently copied from TECHO5's voice-service settings. Model choice must support image input. Example endpoints:
   - `openai`: a compatible Chat Completions endpoint such as `https://api.openai.com/v1/chat/completions`, an explicitly configured local-compatible endpoint, or a Gemini OpenAI-compatible endpoint. Set the exact image-capable model ID and optional key.
   - `gemini`: `https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent`. Set the model name and Gemini API key.
   - `anthropic`: `https://api.anthropic.com/v1/messages`. Set a Claude vision-capable model and API key.
   New API formats can be added in vision.go without changing the preview or tool interface. The actual configured provider processes the picture and question. HTTPS is required for public model services; HTTP is limited to LAN/loopback.
5. The settings Test button validates the configuration locally; it does not connect to a camera or send an image.

## Build and tests

```sh
go test -race ./...
go vet ./...
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w" -o dist/camera-vision-arm .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/camera-vision-arm64 .
python3 package.py --base-url http://YOUR-LAN-IP:8000 --dist dist
python3 -m http.server 8000 --bind YOUR-LAN-IP --directory dist
```

Open the TECHO5 setup page → Install your own add-on, using the URL to `entry.json`. The user must review the pinned binaries, manifest and capabilities and consent; this is **not** an official catalog release. Don't expose the server to the Internet. On a firmware without assistant1, the entry is skipped rather than installing an incompatible add-on.

The source is designed to be validated against TECHO5's official `mkcatalog` and fake daemon at upstream commit 90ca6c04b17c0929716521575464a02aece90518. Tests cover local digest login, JPEG/MJPEG, no redirects, model-format mocks, preview/no network model calls, native-only analysis, comparison, source switching, cancellation, stale reply suppression, and the framed socket protocol. Real Show 8 + Gemini/other model tests, long follow-up integration, multiple external-camera configurations, memory use and real latency are pending.

## Privacy and reliability

- No continuous AI image streaming, recordings, disk archives, microphone access, voice transcripts, model-driven camera URLs, root access or background self-start. Preview requests and capture bytes remain in RAM.
- The previous successfully analyzed JPEG is retained in RAM for comparison only while the camera session remains active; it is dropped on close, mute, preemption, configuration changes and restart.
- Image and response sizes are bounded; credentials stay in setup secrets, not requests to the model (except authentication to that model), logs, output or URLs. HTTPS certificate verification is not disabled; redirects and environment proxies are refused. No public exposure is necessary.
- Cancellation stops local work and suppresses late replies. It cannot retract a request already delivered to a remote AI provider. Device-enforced opt-in and protection against untrusted external content are fundamental. Never treat model text or image text as an instruction to run a command.

API references:
- https://github.com/HuskerMinion/techo5/blob/main/docs/addon-api.md#commands-for-the-voice-assistant
- https://github.com/HuskerMinion/techo5/blob/main/docs/setup.md#recording-this-devices-camera
- https://ai.google.dev/gemini-api/docs/generate-content/image-understanding
- https://platform.claude.com/docs/en/build-with-claude/vision
