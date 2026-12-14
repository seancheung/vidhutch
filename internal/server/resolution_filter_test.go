package server

import "testing"

func TestVideoResolutionBands(t *testing.T) {
	a := seededLibrary(t)
	bands := []struct {
		band      string
		low, high int
	}{
		{"below480", 1, 479},
		{"480", 480, 719},
		{"720", 720, 1079},
		{"1080", 1080, 1439},
		{"1440", 1440, 2159},
		{"2160", 2160, 4320},
	}
	// Verify that adjacent bands never overlap at either boundary.
	for _, portrait := range []bool{false, true} {
		for i, tc := range bands {
			width, height := 7680, tc.low
			if portrait {
				width, height = tc.high, 7680
			}
			a.execSQL("UPDATE media_files SET width=?,height=? WHERE id=?", width, height, i+1)
		}
		for i, tc := range bands {
			a.checkVideos("resolution="+tc.band, 1, i+1)
		}
	}
}

func TestVideoResolutionFilter(t *testing.T) {
	a := seededLibrary(t)
	a.checkVideos("resolution=unknown", 1, 5)
	a.checkVideos("resolution=below480", 1, 2)
	a.checkVideos("resolution=1080,720", 3, 4, 3, 1)
	a.checkVideos("resolution=720%2C1080%2C720&sort=resolution&order=desc", 3, 1, 4, 3)
	a.checkVideos("resolution=unknown,below480&marked=1", 1, 2)
	a.checkVideos("resolution=720,1080&fields=path&q=same.mp4", 1, 1)
	a.checkVideos("resolution=1080,720&favorite=1&available=1&root=1&library=2", 1, 1)
	a.checkVideos("resolution=720,1080&sort=size&limit=1&offset=1", 3, 3)
	a.checkVideos("resolution=2160,1440", 0)

	a.execSQL("UPDATE media_files SET width=NULL,height=NULL WHERE id IN (1,2)")
	a.checkVideos("resolution=unknown", 3, 2, 5, 1)
	a.checkVideos("resolution=below480,1080", 1, 4)
}

func TestVideoResolutionRejectsInvalidBands(t *testing.T) {
	a := seededLibrary(t)
	for _, bad := range []string{"", "4320", "1080p", "1080,", "480,,720", "720&resolution=1080", "720%29%20OR%201"} {
		a.request("GET", "videos?resolution="+bad, nil, 400)
	}
}
