package tower

import (
	"context"
	"strings"

	"github.com/ethanrous/weblens/modules/wlerrors"
)

var (
	// ErrNilTower indicates a nil tower instance was provided.
	ErrNilTower = wlerrors.New("tower is nil")
	// ErrEmptyID indicates a tower has an empty ID.
	ErrEmptyID = wlerrors.New("tower ID is empty")
	// ErrEmptyName indicates a tower has an empty name.
	ErrEmptyName = wlerrors.New("tower name is empty")
	// ErrEmptyRole indicates a tower has an empty role.
	ErrEmptyRole = wlerrors.New("tower role is empty")
	// ErrEmptyAddress indicates a tower has an empty address.
	ErrEmptyAddress = wlerrors.New("tower address is empty")
	// ErrEmptyPort indicates a tower has an empty port.
	ErrEmptyPort = wlerrors.New("tower port is empty")
)

func validateNewTower(_ context.Context, t *Instance) error {
	if t == nil {
		return wlerrors.WithStack(ErrNilTower)
	}

	if t.TowerID == "" {
		return wlerrors.WithStack(ErrEmptyID)
	}

	// The ID is the name of a folder on a backup server
	if strings.ContainsAny(t.TowerID, "./") {
		return wlerrors.Errorf("invalid tower ID [%s]", t.TowerID)
	}

	// A server has no name before its setup
	if t.Name == "" && t.Role != RoleUninitialized {
		return wlerrors.WithStack(ErrEmptyName)
	}

	if t.Role == "" {
		return wlerrors.WithStack(ErrEmptyRole)
	}

	// local, err := GetLocal(ctx)
	// if err != nil {
	// 	return err
	// }
	//
	// if local.Role == RoleBackup && t.Role == RoleCore {
	// 	if t.Address == "" {
	// 		return errors.WithStack(ErrEmptyAddress)
	// 	}
	// }

	return nil
}
