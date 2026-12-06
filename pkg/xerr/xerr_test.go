package xerr_test

import (
	"errors"
	"fmt"
	"io/fs"
	"testing"

	"github.com/gfx-labs/acphost/pkg/xerr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPermanentf(t *testing.T) {
	err := xerr.Permanentf("no %s at %q", "helper", "/x")
	assert.EqualError(t, err, `no helper at "/x"`)

	var perm *xerr.PermanentError
	require.ErrorAs(t, err, &perm)
	assert.EqualError(t, perm.Err, `no helper at "/x"`)
}

// Permanentf formats like fmt.Errorf, so %w keeps the cause reachable.
func TestPermanentfWraps(t *testing.T) {
	err := xerr.Permanentf("open spec: %w", fs.ErrNotExist)
	assert.ErrorIs(t, err, fs.ErrNotExist)
	var perm *xerr.PermanentError
	assert.ErrorAs(t, err, &perm)
}

func TestPermanentErrorMethods(t *testing.T) {
	cause := errors.New("boom")
	e := &xerr.PermanentError{Err: cause}
	assert.Equal(t, "boom", e.Error())
	assert.Same(t, cause, e.Unwrap())
	assert.ErrorIs(t, e, cause)
}

// A caller that wraps the error again can still tell it is permanent.
func TestPermanentThroughWrapping(t *testing.T) {
	err := fmt.Errorf("spawn: %w", xerr.Permanentf("bad config"))
	var perm *xerr.PermanentError
	require.ErrorAs(t, err, &perm)
	assert.EqualError(t, err, "spawn: bad config")

	var none *xerr.PermanentError
	assert.False(t, errors.As(errors.New("plain"), &none))
}
