package core

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

type Media struct {
	Format, Container, Language string
	Height                      int
	Audio, Cookies              bool
	Zen                         bool `json:",omitempty"`
}

var mediaID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

func (m Media) Extension() string {
	if m.Container != "" {
		return m.Container
	}
	if m.Audio {
		return "mp3"
	}
	return "mkv"
}
func (m Media) Validate() error {
	if m.Zen && m.Cookies {
		return errors.New("choose Zen or a cookie file")
	}
	if m.Height < 0 || m.Height > 16384 || m.Audio && m.Height != 0 || m.Format != "" && (!mediaID.MatchString(m.Format) || m.Height != 0) || m.Language != "" && !mediaID.MatchString(m.Language) {
		return errors.New("invalid media format, height or language")
	}
	switch m.Extension() {
	case "mp4", "mkv", "webm":
		if !m.Audio {
			return nil
		}
	case "mp3", "m4a", "opus", "flac":
		if m.Audio {
			return nil
		}
	}
	return errors.New("unsupported media container for this mode")
}

var youtubeID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// Only explicit YouTube page URLs may opt into browser authentication.
func YouTube(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	switch strings.ToLower(u.Host) {
	case "youtube.com", "www.youtube.com", "m.youtube.com":
		return u.Path == "/watch" && youtubeID.MatchString(u.Query().Get("v")) || u.Path == "/playlist" && youtubeID.MatchString(u.Query().Get("list"))
	case "youtu.be":
		return youtubeID.MatchString(strings.TrimPrefix(u.Path, "/"))
	}
	return false
}
func YouTubePlaylist(raw string) bool {
	if !YouTube(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	return u.Path == "/playlist" && !strings.EqualFold(u.Host, "youtu.be")
}
