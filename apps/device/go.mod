module github.com/LaplacianAI/openarity/apps/device

go 1.27.5

require (
	github.com/LaplacianAI/openarity/sdk/stream v0.4.5
	github.com/zalando/go-keyring v0.2.8
	golang.org/x/text v0.45.0
)

require (
	github.com/danieljoos/wincred v1.2.3 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	golang.org/x/sys v0.27.0 // indirect
)

replace github.com/LaplacianAI/openarity/sdk/agent => ../../sdk/agent

replace github.com/LaplacianAI/openarity/sdk/stream => ../../sdk/stream
