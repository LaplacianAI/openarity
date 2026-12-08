package keeper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// speaks is whether a room that answered as ready speaks the contract w asks
// for. Only a team's own image is asked: its rooms carry the shim of whatever
// tag it was built FROM. One that says less, or nothing (an image from before
// the header), or what is not a version, is sandbox.ErrRefused, told so the
// person can rebuild it. The header guards compatibility, not trust: a room
// that lies about it gets nothing it did not already have.
func (k *Keeper) speaks(h http.Header, w Want) error {
	if w.contract == 0 {
		return nil
	}
	said, err := strconv.ParseUint(h.Get(sandbox.RoomContractHeader), 10, 16)
	if err != nil {
		said = 0
	}
	if int(said) >= w.contract {
		return nil
	}
	return fmt.Errorf("%w: the team's own room image is older than this Openarity: its rooms speak version %d "+
		"of the room contract and the brain needs %d. Nothing ran, and calling again will not help: tell the person "+
		"that a team admin must rebuild the image FROM %s, push it under a new tag or digest, and save that "+
		"reference in Settings, under Sandbox; saving the same reference again keeps the room it has",
		sandbox.ErrRefused, said, w.contract, k.images.base())
}

// restop stops again a room resumed only to be refused, on a context that
// outlives the caller's, as remove does: a running room costs money.
func (k *Keeper) restop(ctx context.Context, rooms sandbox.Rooms, row *db.SandboxRoom) {
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeTimeout)
	defer cancel()
	if err := rooms.Stop(sctx, row.RoomID); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		k.logger.WarnContext(ctx, "keeper: a room refused for its age was not stopped again",
			"owner_kind", row.OwnerKind, "owner_id", row.OwnerID, "room", row.RoomID, "error", err)
	}
}
