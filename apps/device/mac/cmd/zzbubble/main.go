//go:build darwin

// zzbubble reads or presses the bubble with the hands themselves. Only for a trial.
package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
)

func main() {
	code := 0
	hands.Main(func() {
		pid, _ := strconv.Atoi(os.Args[1])
		h, app, ctx := hands.New(), act.App{PID: pid, Name: "Openarity"}, context.Background()
		if len(os.Args) > 2 && os.Args[2] == "esc" { // as an agent would, in another app
			for range 2 {
				fmt.Println("esc:", h.Keys(ctx, app, steps.Keys{Key: "esc"}))
				time.Sleep(100 * time.Millisecond)
			}
			return
		}
		v, err := h.Read(ctx, app)
		fmt.Println(v.List().Text, err)
		if len(os.Args) > 3 && os.Args[2] == "press" {
			all, _ := v.Named(os.Args[3], false)
			if len(all) == 0 {
				fmt.Println("no such button")
				code = 1
				return
			}
			fmt.Println("pressed:", h.Press(ctx, app, all[0]))
		}
	})
	os.Exit(code)
}
