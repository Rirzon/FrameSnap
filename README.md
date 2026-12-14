# FrameSnap

Capture a frame from an OBS source and open it in Lightshot. Designed for console players, capture cards and dual-PC setups.

## Download

[Download FrameSnap.exe](https://github.com/Rirzon/FrameSnap/releases/latest/download/FrameSnap.exe)

FrameSnap is portable. No installation is required. OBS Studio and Lightshot must already be installed.

## Requirements

- Windows 10 or 11 (x64)
- OBS Studio with WebSocket v5 enabled
- Lightshot running with Print Screen assigned to its screenshot action

## Setup

1. In OBS, open Tools > WebSocket Server Settings. Enable the server and authentication. Note the port and password.
2. Run `FrameSnap.exe`. If you used the previous script on this Windows account, FrameSnap attempts to import its local settings. Otherwise the settings window opens.
3. Enter `127.0.0.1` if OBS is on this PC, or the private LAN address of the OBS PC. The default port is `4455`.
4. Enter the WebSocket password, select Connect, choose the source and select Save. Settings are saved without capturing an image or closing the settings window. Close the window when finished.
5. Run `FrameSnap.exe` again to capture. Lightshot opens on the captured frame. Select a region and use the normal Lightshot controls to copy, save or upload.

The source list excludes known audio-only input types and retains video inputs, scenes and unknown third-party input types. Hidden video inputs remain selectable.

Run `FrameSnap.exe settings` to change the connection or source. The `/setup` argument also works. To launch from a controller, assign `FrameSnap.exe` to its application-launch action. In Stream Deck, use System > Open. No plugin is required.

The preview fills the primary monitor while preserving the aspect ratio. Frames are drawn without resampling when the fitted dimensions match the source. When scaling is needed, FrameSnap uses high-quality Windows HALFTONE rendering. If rendering fails, FrameSnap reports an error rather than switching to a lower-quality mode. When the pointer is on a different monitor, FrameSnap moves it to the primary monitor before invoking Lightshot. The preview closes after Lightshot loses focus if its foreground window was detected. Press Esc in the preview to close it manually, or F9 to retry Print Screen if needed. If Windows Snipping Tool opens instead, disable the Windows Print Screen snipping shortcut and check Lightshot's hotkey.

Run `FrameSnap.exe preview` to show the captured frame without launching Lightshot. Press F9 to invoke Lightshot or Esc to close. Run `FrameSnap.exe diagnose` to explicitly save the original OBS image to a temporary PNG and open it in the default image viewer. Delete the temporary PNG after diagnosis.

## Privacy and compatibility

During normal capture, FrameSnap does not save screenshots or upload them. The optional diagnostic command saves a temporary PNG. Lightshot handles all selection, saving and sharing. Its upload action uses Lightshot's own service. OBS WebSocket authentication does not encrypt the connection or image data; use localhost or a trusted private network and do not expose OBS WebSocket to the internet. The saved password is protected using Windows DPAPI for the current Windows user. Settings are stored in `%LOCALAPPDATA%\FrameSnap\settings.json`.

OBS supplies the PNG at source dimensions; Lightshot captures the displayed preview, so the final crop is limited by the primary display resolution. Sources that cannot render a screenshot (including protected or unavailable video) are not supported. FrameSnap requires a working Lightshot Print Screen shortcut and foreground-window access; different Windows or Lightshot configurations may require manually pressing F9 or Esc.

FrameSnap runs only when launched. It is not a background service. This build is unsigned. The capture workflow was tested with an Elgato HD60 X on a dual-PC setup. Compatibility with other capture sources, display configurations and remote OBS connections may vary.

## Build

Install Go 1.22 or later, then run `build.ps1` on Windows. No third-party Go modules are required. Run `go test ./...` to test the OBS protocol logic.

## License

MIT. See LICENSE.
