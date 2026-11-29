package enable

import (
	"os"
	"path/filepath"
)

const (
	projectDir    = ".punt-labs/beadle"
	localDir      = ".punt-labs/local/beadle"
	projectMarker = projectDir + "/enabled"
	localMarker   = localDir + "/enabled"
	localDisabled = localDir + "/disabled"
	projectOptOut = projectDir + "/opt-out"
)

// State describes the checkout's effective enablement and the marker deciding it.
type State struct {
	Enabled     bool   `json:"enabled"`
	Marker      string `json:"marker,omitempty"`
	SharedGuide bool   `json:"shared_guide"`
}

// Effective reads marker state in precedence order. An empty checkout is off.
func Effective(root string) State {
	if root == "" {
		return State{}
	}
	shared := regular(root, projectMarker)
	for _, marker := range []string{projectOptOut, localDisabled, projectMarker, localMarker} {
		if regular(root, marker) {
			return State{
				Enabled:     marker == projectMarker || marker == localMarker,
				Marker:      marker,
				SharedGuide: shared,
			}
		}
	}
	return State{}
}

func regular(root, rel string) bool {
	info, err := os.Lstat(filepath.Join(root, rel))
	return err == nil && info.Mode().IsRegular()
}

func (s State) String() string {
	if s.Enabled {
		return "on (" + s.Marker + ")"
	}
	if s.SharedGuide {
		return "off (" + s.Marker + "; shared guide still loads)"
	}
	if s.Marker != "" {
		return "off (" + s.Marker + ")"
	}
	return "off (no enabled marker)"
}
