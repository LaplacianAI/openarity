//go:build !darwin

package main

import (
	"context"
	"errors"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
)

func (mac) Hands() (on act.Computer, done func())     { return nil, func() {} }
func (mac) Microphone() speech.Microphone             { return nil }
func (mac) Voice() (providers.Voices, speech.Speaker) { return nil, nil }
func (mac) Allowed() bool                             { return false }
func (mac) Away() (bool, time.Duration)               { return false, 0 }
func (mac) Allow(context.Context) error               { return errors.New("this is for a Mac") }
func (mac) MaySee() bool                              { return false }
func (mac) AllowPictures(context.Context) error       { return errors.New("this is for a Mac") }

func memory() int64 { return 8 << 30 }

func withHands(do func()) { do() }
