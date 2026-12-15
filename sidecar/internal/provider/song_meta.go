package provider

import "github.com/yaw0110/opentone/sidecar/internal/model"

// songPlayable reads the playable flag a source put in Extra; unknown counts as playable.
func songPlayable(s model.Song) bool {
	if s.Extra != nil {
		switch s.Extra["playable"] {
		case "false", "0":
			return false
		case "true", "1":
			return true
		}
	}
	return true
}
