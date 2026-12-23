package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"haul/internal/core"
	"haul/internal/media"
)

type mediaReady struct {
	seq  int
	info media.Info
	err  error
}

type mediaChoice struct {
	label string
	opt   core.Media
}

func (m *model) loadFormats(page string) tea.Cmd {
	m.mode = "extract"
	m.previewSeq++
	seq := m.previewSeq
	m.pending.URLs = []string{page}
	zen := m.pending.Op == "add-zen"
	playlist := core.YouTubePlaylist(page)
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelPreview = cancel
	return func() tea.Msg {
		defer cancel()
		info, err := media.Preview(ctx, page, core.Media{Zen: zen}, playlist)
		return mediaReady{seq, info, err}
	}
}

func (m *model) showFormats(v mediaReady) {
	if m.mode != "extract" || m.previewSeq != v.seq {
		return
	}
	if v.err != nil {
		m.mode = ""
		m.notice = v.err.Error()
		return
	}
	m.mode, m.index, m.mediaTitle = "formats", 0, v.info.Title
	if len(m.pending.URLs) == 1 && core.YouTubePlaylist(m.pending.URLs[0]) {
		pages, err := v.info.Pages()
		if err != nil || len(pages) == 0 {
			m.mode = ""
			m.notice = "Playlist has unavailable entries"
			return
		}
		m.pending.URLs = pages
		m.pending.MediaTitles = v.info.Titles()
		m.mediaTitle = fmt.Sprintf("%d videos  %s", len(pages), v.info.Title)
		m.formats = []mediaChoice{{"Best video and audio", core.Media{}}, {"Up to 720p with audio", core.Media{Height: 720}}, {"Audio only", core.Media{Audio: true}}}
		return
	}
	m.formats = []mediaChoice{{"Best video and audio", core.Media{}}, {"Audio only", core.Media{Audio: true}}}
	for _, f := range v.info.Formats {
		audio := f.VCodec == "none"
		label := fmt.Sprintf("%s  %dp  %s", f.ID, f.Height, core.Clean(f.Ext))
		if audio {
			label = f.ID + "  audio only"
		}
		if !audio && f.ACodec == "none" {
			label += "  video only"
		}
		m.formats = append(m.formats, mediaChoice{label, core.Media{Format: f.ID, Audio: audio}})
	}
}

func (m *model) formatView(h int) []string {
	lines := []string{m.accent("  Format  " + m.mediaTitle)}
	for i := max(0, m.index-h+2); i < len(m.formats) && len(lines) < h; i++ {
		prefix := "  "
		if i == m.index {
			prefix = "> "
		}
		lines = append(lines, m.paint(prefix+m.formats[i].label, m.colors.Text, i == m.index, i == m.index))
	}
	return lines
}
