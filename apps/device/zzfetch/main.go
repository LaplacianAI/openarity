// zzfetch gets the small model for a trial, is ended on the way, and goes on.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/local"
)

func main() {
	get := func(most time.Duration) (string, error) {
		ctx, end := context.WithTimeout(context.Background(), most)
		defer end()
		began, last, n := time.Now(), int64(0), 0
		path, err := hub.Get(ctx, local.Qev, os.Args[1], func(at int64, waits error) {
			if n++; n%8 == 1 || waits != nil {
				fmt.Printf("%6.1f s  %d of %d MB  %v\n", time.Since(began).Seconds(), at/1e6, local.Qev.Size/1e6, waits)
			}
			last = at
		})
		fmt.Printf("%6.1f s  at %d MB: %q, %v\n", time.Since(began).Seconds(), last/1e6, path, err)
		return path, err
	}
	if _, err := get(1500 * time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		fmt.Println("it was not ended on the way")
	}
	all, _ := os.ReadDir(os.Args[1])
	fmt.Println("there is", all)
	path, err := get(10 * time.Minute)
	if err != nil {
		os.Exit(1)
	}
	if again, err := get(time.Second); err != nil || again != path {
		os.Exit(1)
	}
	fmt.Println(path)
}
