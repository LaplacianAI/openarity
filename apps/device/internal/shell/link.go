package shell

import (
	"context"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/link"
)

// Link links a computer to a team on a server, and keeps its key. opened is told of the
// page where they say yes, and why their browser did not open it, if it did not.
func Link(ctx context.Context, on System, server, version string, opened func(page string, err error)) (keys.Link, error) {
	got, err := link.Run(ctx, server, link.Device{Name: on.Name(ctx), Platform: on.Platform(), Version: version}, func(page string) error {
		opened(page, on.Browse(ctx, page))
		return nil
	})
	if err != nil {
		return keys.Link{}, err
	}
	l := keys.Link{Server: server, Team: got.Team, Device: got.Name, Key: got.Key}
	if err := keys.Save(l); err != nil { // one that cannot keep its key is not linked
		_ = agents.New(server, got.Key).SignOut(context.WithoutCancel(ctx))
		return keys.Link{}, err
	}
	return l, nil
}

// link waits until they say which server their team is on, and links this computer to it.
// Another server, or the same again as when they closed the page, comes in place of it.
func (s *Shell) link(ctx context.Context) {
	s.change(func() { s.early = false })
	var address string
	select {
	case <-ctx.Done():
		return
	case address = <-s.toLink:
	}
	for ctx.Err() == nil {
		server, err := agents.Server(address)
		if err != nil {
			s.change(func() { s.now.Why = s.named(Clean(err.Error())) })
			return
		}
		s.change(func() { s.now.Browser, s.now.Page, s.now.Why = true, "", "" })
		trying, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			_, err := Link(trying, s.o.System, server, s.o.Version, func(page string, err error) {
				if err != nil {
					s.change(func() { s.now.Page = page })
				}
			})
			done <- err
		}()
		anew := false
		select {
		case err = <-done:
		case address = <-s.toLink:
			stop()
			err, anew = <-done, true
		}
		stop()
		if err == nil || !anew {
			s.change(func() {
				s.now.Browser, s.now.Page = false, ""
				if err != nil && ctx.Err() == nil {
					s.now.Why = s.named(Clean(err.Error()))
				}
			})
			return
		}
	}
}
