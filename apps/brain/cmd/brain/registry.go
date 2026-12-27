package main

import (
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/custom"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/device"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
)

func newRegistry() (gateway.Registry, error) {
	return gateway.NewRegistry(
		custom.New(),
		slack.New(),
		telegram.New(),
		whatsapp.New(),
		device.New(),
	)
}
