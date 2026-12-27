//go:build !darwin

package main

import (
	"context"
	"errors"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

func (mac) Hands() (on act.Computer, done func()) { return nil, func() {} }
func (mac) Allowed() bool                         { return false }
func (mac) Allow(context.Context) error           { return errors.New("this is for a Mac") }

func withHands(do func()) { do() }
