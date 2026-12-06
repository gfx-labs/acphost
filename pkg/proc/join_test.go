package proc

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDropUnsharePid(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{"nil", nil, nil},
		{"empty", []string{}, []string{}},
		{"absent", []string{"bwrap", "--unshare-net", "--", "sh"}, []string{"bwrap", "--unshare-net", "--", "sh"}},
		{"one", []string{"bwrap", "--unshare-pid", "--unshare-net", "--", "sh"}, []string{"bwrap", "--unshare-net", "--", "sh"}},
		{"only", []string{"--unshare-pid"}, []string{}},
		{"repeated", []string{"--unshare-pid", "a", "--unshare-pid"}, []string{"a"}},
		// Only the exact flag goes; a look-alike is some other argument.
		{"look-alikes stay", []string{"--unshare-pid=1", "--unshare-pids", "unshare-pid"}, []string{"--unshare-pid=1", "--unshare-pids", "unshare-pid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := dropUnsharePid(append([]string(nil), tc.in...))
			assert.Equal(t, len(tc.want), len(got))
			assert.ElementsMatch(t, tc.want, got)
			if len(tc.want) > 0 {
				assert.Equal(t, tc.want, got, "order is kept")
			}
		})
	}
}
