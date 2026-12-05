module github.com/Sauzze/smolcorp

go 1.27.2

require (
	fyne.io/systray v1.12.2
	github.com/anthropics/anthropic-sdk-go v1.78.0
	github.com/aymanbagabas/go-pty v0.2.3
	github.com/godbus/dbus/v5 v5.2.2
	github.com/jchv/go-webview2 v0.0.0-20260205173254-56598839c808
	github.com/zalando/go-keyring v0.2.8
	golang.org/x/sys v0.49.0
	golang.org/x/term v0.47.0
	rsc.io/qr v0.2.0
)

require (
	github.com/bahlo/generic-list-go v0.2.0 // indirect
	github.com/buger/jsonparser v1.1.2 // indirect
	github.com/creack/pty v1.1.24 // indirect
	github.com/danieljoos/wincred v1.2.3 // indirect
	github.com/invopop/jsonschema v0.14.0 // indirect
	github.com/jchv/go-winloader v0.0.0-20250406163304-c1995be93bd1 // indirect
	github.com/pb33f/ordered-map/v2 v2.3.1 // indirect
	github.com/standard-webhooks/standard-webhooks/libraries v0.0.1 // indirect
	github.com/tidwall/gjson v1.18.0 // indirect
	github.com/tidwall/match v1.1.1 // indirect
	github.com/tidwall/pretty v1.2.1 // indirect
	github.com/tidwall/sjson v1.2.5 // indirect
	github.com/u-root/u-root v0.16.0 // indirect
	go.yaml.in/yaml/v4 v4.0.0-rc.2 // indirect
	golang.org/x/crypto v0.56.0 // indirect
	golang.org/x/sync v0.18.0 // indirect
)

// The tray: fyne.io/systray v1.12.2 with one addition, ShowBalloon on Windows (third_party/systray/SMOLCORP.md).
replace fyne.io/systray => ./third_party/systray
