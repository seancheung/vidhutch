package share

import "testing"

func TestPrefix(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                  "",
		"SMB://NAS/Films/":                  "smb://nas/Films",
		"ftp://192.168.3.2/path to/media2/": "ftp://192.168.3.2/path%20to/media2",
		"smb://nas:445/A%20B/%23@%25":       "smb://nas:445/A%20B/%23%40%25",
		"ftp://[::1]:2121/":                 "ftp://[::1]:2121",
		"file:///d:/":                       "file:///D:/",
		"file://D:/My Videos/":              "file:///D:/My%20Videos",
		"FILE://localhost/d:/A+%20B/":       "file:///D:/A%2B%20B",
		"file:///E:/旅行/%23@%25":             "file:///E:/%E6%97%85%E8%A1%8C/%23%40%25",
	} {
		if value, err := Normalize(raw); err != nil || value != want {
			t.Errorf("Normalize(%q)=%q,%v", raw, value, err)
		}
		if value, err := Normalize(want); err != nil || value != want {
			t.Errorf("not idempotent: %q", want)
		}
	}
	for _, raw := range []string{"smb://host", "smb://host/", "ftp://:20", "ftp://host:", "smb://n:0/share",
		"http://nas/media", "smb://u:p@host/share", "smb://@host/share", "smb://host:65536/share", "ftp://host:abc",
		"smb://nas/path?", "smb://nas/path#", "smb://nas/path?x", "smb://nas/path#f", "ftp://host//", "ftp://host//x", "ftp://host/x//y",
		"smb://nas\\share", "smb://nas/./share", "smb://nas/share/%2e%2e", "smb://nas/share/%2f", "smb://nas/%5C", "ftp://x/a%0Ab",
		"ftp://host/%00", "ftp://host/%zz", "ftp://[localhost]/abc", "ftp://[fe80::1%25eth0]", "ftp://.", "ftp://bad host/",
	} {
		if value, err := Normalize(raw); err == nil {
			t.Errorf("accepted %q as %q", raw, value)
		}
	}
}

func TestLocalFile(t *testing.T) {
	const relative = "clips/旅行 #1%20 +@.mkv"
	for _, tc := range []struct{ prefix, uri, target string }{
		{"file:///d:/", "file:///D:/", `D:\`},
		{"file://D:/Videos", "file:///D:/Videos/", `D:\Videos\`},
		{"file://localhost/f:/A%20B/100%25/", "file:///F:/A%20B/100%25/", `F:\A B\100%\`},
	} {
		got, err := Join(tc.prefix, relative)
		if err != nil || got != tc.uri+"clips/%E6%97%85%E8%A1%8C%20%231%2520%20%2B%40.mkv" {
			t.Errorf("Join(%q) = %q, %v", tc.prefix, got, err)
		}
		if target, err := LocalPath(got); err != nil || target != tc.target+`clips\旅行 #1%20 +@.mkv` {
			t.Errorf("LocalPath(%q) = %q, %v", got, target, err)
		}
	}
}

func TestInvalidLocalPaths(t *testing.T) {
	for _, raw := range []string{
		"file://", "file:///", "file://D:", "file:///D:", "file:///D:relative", "file:/D:/Media", "file:D:/Media",
		"file://host/D:/media", "file://localhost:80/D:/media", "file://user@localhost/D:/media",
		"file:///tmp/media", "file:////nas/share", "file:///1:/media", "file:///D://", "file:///D:/dir//sub",
		"file:///D:/a?x=1", "file:///D:/a#b", "file:///D:/a/%2e%2E/b", "file:///D:/a b%2fc",
		"file:///D:/%5C%5Cserver", "file:///D:/bad%00", "file:///D:/%FF", "file:///D:/nul.mp4", "file:///D:/a%3Ab",
	} {
		if _, err := Normalize(raw); err == nil {
			t.Errorf("accepted prefix %q", raw)
		}
		if _, err := LocalPath(raw); err == nil {
			t.Errorf("converted %q", raw)
		}
	}
	for _, name := range []string{"../file", "dir/../file", "C:/other", "//nas/share", `a\b`, "a/stream:video",
		"a/CON", "Lpt1.mp4", "com².mp4", "aux .avi", "a./b", "a /b", "invalid?.mp4", "a|b", "a*b", "file\x00"} {
		if _, err := Join("file:///D:/Movies", name); err != ErrPath {
			t.Errorf("invalid relative path %q: %v", name, err)
		}
	}
}

func TestJoin(t *testing.T) {
	got, err := Join("ftp://192.168.3.2/path to/media2/", "clips/A #1%.mkv")
	if err != nil || got != "ftp://192.168.3.2/path%20to/media2/clips/A%20%231%25.mkv" {
		t.Fatal(got, err)
	}
	got, err = Join("smb://nas/video", "A%20B/one?two.mp4")
	if err != nil || got != "smb://nas/video/A%2520B/one%3Ftwo.mp4" {
		t.Fatal(got, err)
	}
	for _, path := range []string{"", "/file", "file/", "C:/file", "folder//file", "\\share", "../x", "a/./b", "a/../b", "\x00", "a/\n/b", "//host/file", "ftp://host/file"} {
		if _, err := Join("smb://nas/media", path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}
