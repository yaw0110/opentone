package api

import (
	"fmt"

	"github.com/yaw0110/opentone/sidecar/internal/tools"
)

// withSummaries attaches the approval-card sentence to the tools that change
// something. Kept apart from the definitions so the MCP-facing tables stay as they were.
func (s *Server) withSummaries(list []tools.Tool) []tools.Tool {
	sums := map[string]func(map[string]any) string{
		"create_playlist": func(a map[string]any) string {
			n := len(refsOf(a))
			if n == 0 {
				return fmt.Sprintf("新建歌单『%s』", argString(a, "name"))
			}
			return fmt.Sprintf("新建歌单『%s』并加入 %s", argString(a, "name"), s.songsPhrase(a))
		},
		"add_to_playlist": func(a map[string]any) string {
			return fmt.Sprintf("向歌单『%s』添加 %s", s.playlistName(a), s.songsPhrase(a))
		},
		"remove_from_playlist": func(a map[string]any) string {
			return fmt.Sprintf("从歌单『%s』移除 %s", s.playlistName(a), s.songsPhrase(a))
		},
		"reorder_playlist": func(a map[string]any) string {
			return fmt.Sprintf("调整歌单『%s』的顺序", s.playlistName(a))
		},
		"rename_playlist": func(a map[string]any) string {
			return fmt.Sprintf("把歌单『%s』改名为『%s』", s.playlistName(a), argString(a, "name"))
		},
		"delete_playlist": func(a map[string]any) string {
			return fmt.Sprintf("删除歌单『%s』", s.playlistName(a))
		},
		"play": func(a map[string]any) string {
			switch argString(a, "mode") {
			case "next":
				return "把 " + s.songsPhrase(a) + " 插到下一首播放"
			case "append":
				return "把 " + s.songsPhrase(a) + " 加到播放队列末尾"
			default:
				return "播放 " + s.songsPhrase(a)
			}
		},
		"playback_control": func(a map[string]any) string {
			return map[string]string{"pause": "暂停播放", "resume": "继续播放", "next": "播放下一首", "previous": "播放上一首"}[argString(a, "action")]
		},
		"download_songs": func(a map[string]any) string {
			return "下载 " + s.songsPhrase(a)
		},
		"retry_download": func(map[string]any) string { return "重试一个失败的下载" },
	}
	for i := range list {
		if f, ok := sums[list[i].Name]; ok {
			list[i].Summary = f
		}
	}
	return list
}

func refsOf(a map[string]any) []string {
	refs, _ := argStringList(a, "song_refs")
	return refs
}

// songsPhrase is 「『晴天』」 for one known song, otherwise 「12 首歌」.
func (s *Server) songsPhrase(a map[string]any) string {
	refs := refsOf(a)
	if len(refs) == 1 && s.songRefs != nil {
		if song, ok := s.songRefs.Get(refs[0]); ok && song.Name != "" {
			if song.Artist != "" {
				return fmt.Sprintf("『%s』（%s）", song.Name, song.Artist)
			}
			return fmt.Sprintf("『%s』", song.Name)
		}
	}
	return fmt.Sprintf("%d 首歌", len(refs))
}

// playlistName falls back to the id when the playlist is unknown.
func (s *Server) playlistName(a map[string]any) string {
	id := argString(a, "playlist_id")
	if s.db != nil {
		if list, err := s.db.Playlists(); err == nil {
			for _, p := range list {
				if p.ID == id {
					return p.Name
				}
			}
		}
	}
	return id
}
