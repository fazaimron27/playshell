package youtube

import "testing"

func TestValidateAcceptsYouTubeHosts(t *testing.T) {
	for _, url := range []string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"http://youtube.com/channel/UC123",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://music.youtube.com/browse",
		"https://youtu.be/dQw4w9WgXcQ",
	} {
		if err := Validate(url); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", url, err)
		}
		if !IsYouTubeURL(url) {
			t.Errorf("IsYouTubeURL(%q) = false, want true", url)
		}
	}
}

func TestValidateRejectsJunk(t *testing.T) {
	for _, url := range []string{
		"",
		"not a url",
		"youtube.com/watch?v=dQw4w9WgXcQ", // no scheme
		"ftp://www.youtube.com/watch?v=x",
		"https://vimeo.com/12345",
		"https://notyoutube.com/watch?v=x",
	} {
		if err := Validate(url); err == nil {
			t.Errorf("Validate(%q) = nil, want error", url)
		}
		if IsYouTubeURL(url) {
			t.Errorf("IsYouTubeURL(%q) = true, want false", url)
		}
	}
}

func TestCanonicalChannelURLStripsTrailingTab(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://www.youtube.com/channel/UC123/videos", "https://www.youtube.com/channel/UC123"},
		{"https://www.youtube.com/@handle/streams", "https://www.youtube.com/@handle"},
		{"https://www.youtube.com/@handle/", "https://www.youtube.com/@handle"},
		{"https://www.youtube.com/channel/UC123", "https://www.youtube.com/channel/UC123"},
		{"https://youtu.be/c/podcast", "https://youtu.be/c/podcast"}, // unknown tab, unchanged
	}
	for _, tt := range tests {
		got, err := CanonicalChannelURL(tt.in)
		if err != nil {
			t.Errorf("CanonicalChannelURL(%q) = %v, want nil", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("CanonicalChannelURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCanonicalChannelURLErrorsOnInvalid(t *testing.T) {
	if _, err := CanonicalChannelURL("junk"); err == nil {
		t.Error("CanonicalChannelURL(\"junk\") = nil error, want error")
	}
}

func TestCanonicalPlaylistURLNormalizes(t *testing.T) {
	tests := []struct{ in, want string }{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL123", "https://www.youtube.com/playlist?list=PL123"},
		{"https://www.youtube.com/playlist?list=PL123", "https://www.youtube.com/playlist?list=PL123"},
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ&list=PL123&index=3", "https://www.youtube.com/playlist?list=PL123"},
		{"https://youtu.be/watch?v=dQw4w9WgXcQ&list=PL123", "https://www.youtube.com/playlist?list=PL123"},
	}
	for _, tt := range tests {
		got, err := CanonicalPlaylistURL(tt.in)
		if err != nil {
			t.Errorf("CanonicalPlaylistURL(%q) = %v, want nil", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("CanonicalPlaylistURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestCanonicalPlaylistURLErrorsWithoutList(t *testing.T) {
	for _, url := range []string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://www.youtube.com/channel/UC123",
		"https://www.youtube.com/playlist",
		"junk",
	} {
		if _, err := CanonicalPlaylistURL(url); err == nil {
			t.Errorf("CanonicalPlaylistURL(%q) = nil error, want error (no list=)", url)
		}
	}
}
