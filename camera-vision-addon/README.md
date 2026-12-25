# Camera Vision for TECHO5 — experimental 0.2.1

An unprivileged Go add-on for TECHO5 Shows, using the native **assistant1**, **camera1** and **listen1** interfaces. It needs no Home Assistant, separate camera web access, camera passwords, custom wake word or sentence automation. Only the native assistant calls the declared vision tools. The add-on never receives microphone audio or transcripts.

## User experience

- Ask to open the internal camera or any allowed named camera on your TECHO5 device. The device's own live viewer opens, not a series of JPEGs. Use the picture to position an object. Nothing is sent to the vision AI during preview. Frame rate, latency, source support and display are those of the native TECHO5 viewer. Internal live preview and on-demand inspection have been verified on one Show 8 with firmware v1.6.88; external sources still need real-device testing.
- Ask to switch to a different camera. TECHO5 handles the native stream switch, without closing and rebuilding a custom preview. It lists only the cameras the owner has allowed for this add-on. All upstream camera sources are eligible, including the built-in camera, Reolink, go2rtc and optional Home Assistant cameras. The add-on gets only names and stable IDs, never their addresses or passwords. When the built-in camera cannot be identified by its name or the selection is ambiguous, ask which camera instead of guessing.
- After opening or switching, the add-on asks the native assistant to listen on, by default for up to 90 seconds per answer. The owner chooses the maximum on the add-on card (20/30/45/60/90 seconds; upstream defaults to 30). Supported follow-up answers renew the request. The new `continue_camera` command lets the assistant renew it during a nonvisual follow-up about an active camera session without taking a picture. The model must call this tool; the add-on cannot force the native assistant to use it. Ordinary speech turns are not terminated by our preview. The device enforces its own mute, quiet hours, do-not-disturb, alarms and voice-session limits. Direct voice may continue with follow-up questions; realtime sessions end in under five minutes from the wake word. After an expired listening interval, use the wake word again. There is no unlimited always-listening microphone access.
- Ask an explicit visual question (identify an object, read a label, count items, explain a part, etc.). A new still is taken from the **currently displayed native view** via `camera.still`, checked as JPEG (at most 256 KB), and sent with the question to the configured vision AI. If the view is still starting, the add-on retries briefly on transient errors but never substitutes another source. The reply returns in the same assistant conversation via `command.reply`. Identical successful tool calls for the same normalized question, mode and camera in one known voice turn reuse the existing text, with no second capture or provider request. A new listening turn, camera/session change or idle clears this small RAM-only cache; repeated questions in a new turn capture a new picture. No microphone transcripts are needed. No separate speech notification. If a separate web search is necessary, the assistant must follow TECHO5's own tool safety policy (it may require a separate turn; the add-on does not provide web search).
- Ask a new visual question, or compare the current view with the previous successfully analyzed still within the session. A comparison transmits two pictures (previous and current). A successful camera switch preserves the previous image for this explicit use case only.
- Ask to close the camera/stop the session, use TECHO5's native Go home or tap/swipe to close its camera view. The native listening sign can also stop listening. The add-on cancels in-progress local analysis and forgets the previous image when the viewer closes, is replaced, expires or loses permission, or when the device is muted, settings change or the voice turn is canceled/errors. The viewer has a five-minute safety timer per open/switch; it never reopens itself in the background. The device closes the view if the add-on disconnects, stops or is removed. Stopping listening alone via TECHO5's listening sign may leave the viewer open; close it separately if needed.

## Guided observation (future extension)

A separate, explicitly enabled mode could send a bounded sequence of stills to a configured image model for task guidance. The native `camera1` API exposes stills (at most once a second), not a direct video stream to an AI. Current `assistant1` answers a spoken call and cannot initiate a new native realtime voice turn; separate `speak` announcements are routed via Home Assistant, which is not an acceptable replacement for this add-on's HA-independent voice workflow. Do not silently enable periodic capture or claim that 0.2.1 provides autonomous advice. A fully native proactive coach requires further upstream support or a separately consented provider-specific interface. A future design must disclose frequency/duration/model, show ongoing status, allow immediate stop, mute and camera switching, enforce time and cost limits, and never capture in ordinary preview.

## Firmware requirements

The three native capabilities are in upstream `main` as of commit `e132e5a74f8d6d9622e7bc257588242ab9d250c4`. **Use only a released or explicitly compatible test firmware advertising all of `assistant1`, `camera1`, `listen1`, `device1` and `voice1`.** The entry requires them all, so an older version lacking them cannot install this version. We deliberately removed the old JPEG/HTTP fallback from 0.2.0 because the user's goal is native fluid video; 0.1.0 remains in Git history. Do not expect this to work just by installing on an older firmware. The add-on uses the existing native player, not a firmware patch or a second graphical player.

In Realtime Voice TECHO5 waits 10 seconds, then allows up to 60 additional seconds in the background; a late response is delivered with the next spoken turn in the same conversation. Direct Voice waits up to 30 seconds; late replies or listen requests may be refused or ignored. The add-on defaults to an 8-second total capture + model budget to return before the realtime 10-second limit and preserve follow-up listening. If this expires it returns a clear timeout instead of waiting for a late reply; an already transmitted request cannot be recalled. For Direct Voice only, the owner can raise the budget to 25 seconds (5–25 s setting); longer budgets may again lose realtime answers. No automatic provider retries, especially on HTTP 429. Assistant output is limited by the daemon to roughly 4 KB. The add-on cannot override native conversation, safety, display or listening policies.

## Configuration

1. Install the add-on only on a compatible TECHO5 firmware. Review and enable its assistant commands, longer-listening permission and each individual camera in the setup page. No cameras are allowed by default. Choose a listening duration on the add-on's card. No root, no inbound ports.
2. Add/configure camera sources using TECHO5's regular camera settings. There are no separate network-camera addresses or passwords in this add-on, and no camera web endpoint is needed. The owner can revoke access at any time. The built-in shutter, mute, camera privacy indicators and native touch exit remain enforced by the device.
3. Configure one of the model adapters. These are separate credentials and endpoints, not silently copied from TECHO5's voice-service settings. Model choice must support image input. Example endpoints:
   - `openai`: a compatible Chat Completions endpoint such as `https://api.openai.com/v1/chat/completions`, an explicitly configured local-compatible endpoint, or a Gemini OpenAI-compatible endpoint. Set the exact image-capable model ID and optional key.
   - `gemini`: `https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent`. Set the model name and Gemini API key.
   - `anthropic`: `https://api.anthropic.com/v1/messages`. Set a Claude vision-capable model and API key.
   New API formats can be added in vision.go without changing the viewer or tool interface. The configured vision provider processes the still(s) and question; the device's own voice AI receives the text result. HTTPS is required for public model services; HTTP is limited to LAN/loopback.
4. Optionally adjust the add-on's follow-up listening request (20–90 seconds) and analysis time budget (5–25 seconds; 8 recommended for Realtime Voice). The firmware's separately consented maximum always wins. The settings Test button validates the vision configuration locally; it does not connect to a camera or send an image.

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

Open the TECHO5 setup page → Install your own add-on, using the URL to `entry.json`. The user must review the pinned binaries, manifest and capabilities and consent; this is **not** an official catalog release. Don't expose the server to the Internet. The example entry generated in CI must be repinned to the actual LAN serving URL before use.

CI validates the build with TECHO5's official `mkcatalog` and actual fake daemon at the upstream commit above. Unit tests cover provider-format mocks, no camera credentials/HTTP preview, explicit-only stills, native viewer switching, listening request bounds and scope, camera permissions/ambiguity, comparison, mute, close/replacement/revocation, expiry, cancellation and stale reply suppression, and the framed socket protocol. The smoke test uses synthetic native camera pictures and a local mock AI service. The previous 0.2.0 build was verified on a real Show 8 with Gemini (an initial inspection and follow-up listening succeeded; repeated tool calls and HTTP failures were observed). The 0.2.1 build needs real-device validation, as do external cameras, other vision models, memory use and longer follow-up integration.

## Privacy and reliability

- No continuous AI image streaming, recordings, disk archives, microphone access, voice transcripts, model-driven camera URLs, root access or background self-start. The device plays live video locally. Only an explicit native-assistant visual question requests a still, with a follow-up listening interval subject to the owner's TECHO5 consent. Other people speaking nearby during this interval may be heard by the device's own voice service; the add-on does not access the audio.
- The previous successfully analyzed JPEG is retained in RAM for comparison only while the camera session remains active; it is dropped on close, mute, preemption, configuration changes and restart.
- Image and response sizes are bounded; credentials stay in setup secrets, not requests to the model (except authentication to that model), logs, output or URLs. Diagnostics log fixed stage names, elapsed milliseconds, success/failure, configured provider format and numerical HTTP status only; no questions, image bytes, response bodies, endpoint URLs, model outputs or keys. HTTPS certificate verification is not disabled; redirects and environment proxies are refused. No public exposure is necessary.
- Cancellation stops local work and suppresses late replies. It cannot retract a request already delivered to a remote AI provider. Device-enforced opt-in and protection against untrusted external content are fundamental. Never treat model text or image text as an instruction to run a command.

API references:
- https://github.com/HuskerMinion/techo5/blob/main/docs/addon-api.md#commands-for-the-voice-assistant
- https://github.com/HuskerMinion/techo5/blob/main/docs/addon-api.md#listening-on-listen1
- https://github.com/HuskerMinion/techo5/blob/main/docs/addon-api.md#cameras-camera1
- https://ai.google.dev/gemini-api/docs/generate-content/image-understanding
- https://platform.claude.com/docs/en/build-with-claude/vision
