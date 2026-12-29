package herdrtranscript

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// agyImageChat is a conversation folder as agy lays it out, with one
// uploaded picture, and a step sending media with text.
func agyImageChat(t *testing.T) (tr *Transcript, uploads string, send func(text string, uris ...string) string) {
	t.Helper()
	root := t.TempDir()
	logs := filepath.Join(root, "brain", "chat", ".system_generated", "logs")
	uploads = filepath.Join(root, "brain", "chat", ".user_uploaded")
	for _, d := range []string{logs, uploads} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(uploads, "a.jpg"), "jpeg a")
	tr = &Transcript{Path: filepath.Join(logs, "transcript.jsonl"), Format: Agy, Images: NewImageStore(filepath.Join(root, "images"))}
	return tr, uploads, func(text string, uris ...string) string {
		media := []any{}
		for _, u := range uris {
			media = append(media, map[string]any{"mime_type": "image/jpeg", "uri": u})
		}
		return agyTestLine(t, map[string]any{
			"step_index": 0, "type": "USER_INPUT", "created_at": "2026-12-29T01:00:00Z",
			"content": "<USER_REQUEST>\n" + text + "\n</USER_REQUEST>", "media": media,
		})
	}
}

func TestAgyImageOnlyTurn(t *testing.T) {
	tr, uploads, send := agyImageChat(t)
	writeFile(t, tr.Path, send("", filepath.Join(uploads, "a.jpg"))+"\n")

	page, err := tr.ReadBefore(-1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Kind != "user" || page.Items[0].Text != "" || len(page.Items[0].Images) != 1 {
		t.Fatalf("got %+v", page.Items)
	}
	raw, err := os.ReadFile(tr.Images.File(strings.TrimPrefix(page.Items[0].Images[0].URL, ImagePrefix)))
	if err != nil || string(raw) != "jpeg a" {
		t.Fatalf("stored %q, %v", raw, err)
	}

	// Words has the same items and stores nothing.
	words := *tr
	words.Images = NewImageStore(filepath.Join(t.TempDir(), "images"))
	if page, err = words.Words().ReadBefore(-1, 10); err != nil || len(page.Items) != 1 || len(page.Items[0].Images) != 1 {
		t.Fatalf("Words: %+v, %v", page, err)
	}
	if exists(words.Images.Dir) {
		t.Error("Words stored a picture")
	}

	none := &Transcript{Path: tr.Path, Format: Agy}
	if page, err = none.ReadBefore(-1, 10); err != nil || len(page.Items) != 0 {
		t.Fatalf("without a store: %+v, %v", page, err)
	}
}

func TestAgyImagesStayInTheirConversation(t *testing.T) {
	tr, uploads, send := agyImageChat(t)
	outside := filepath.Join(t.TempDir(), "secret.jpg")
	writeFile(t, outside, "secret")
	big := filepath.Join(uploads, "big.jpg")
	writeFile(t, big, "x")
	if err := os.Truncate(big, maxBlobImageBytes+1); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(uploads, "folder.jpg")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(uploads, "empty.jpg")
	writeFile(t, empty, "")
	bad := []string{outside, empty, uploads + "/../../../../" + filepath.Base(filepath.Dir(outside)) + "/secret.jpg", big, folder, "a.jpg"}
	if runtime.GOOS != "windows" {
		link := filepath.Join(uploads, "link.jpg")
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		bad = append(bad, link)
	}
	for _, uri := range bad {
		if items, err := tr.Parse([]byte(send("", uri)), nil); err != nil || len(items) != 0 {
			t.Errorf("%s: got %+v, %v", uri, items, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	// The folder itself moved out of the conversation.
	if err := os.RemoveAll(uploads); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), uploads); err != nil {
		t.Fatal(err)
	}
	if items, err := tr.Parse([]byte(send("", filepath.Join(uploads, "secret.jpg"))), nil); err != nil || len(items) != 0 {
		t.Errorf("linked folder: got %+v, %v", items, err)
	}
}

func TestAgyFullLateUpgradeKeepsImages(t *testing.T) {
	tr, uploads, send := agyImageChat(t)
	uri := filepath.Join(uploads, "a.jpg")
	writeFile(t, tr.Path, send("long\n<truncated 900 bytes>", uri)+"\n")
	items, end, err := tr.ReadFrom(0, map[string]*Item{})
	if err != nil || len(items) != 1 || len(items[0].Images) != 1 {
		t.Fatalf("compact: %+v, %v", items, err)
	}
	writeFile(t, AgyFullPath(tr.Path), send("long and whole", uri)+"\n")
	up, _ := tr.AgyUpgradePending(tr.AgyPendingIn(0, end), nil)
	if len(up) != 1 || up[0].Text != "long and whole" || len(up[0].Images) != 1 {
		t.Fatalf("upgraded: %+v", up)
	}
}

func TestAgyImagesNeedATranscriptPath(t *testing.T) {
	tr, uploads, send := agyImageChat(t)
	t.Chdir(filepath.Dir(uploads))
	line := []byte(send("", filepath.Join(uploads, "a.jpg")))
	for _, path := range []string{"", "transcript.jsonl", ".system_generated/logs/transcript.jsonl"} {
		none := &Transcript{Path: path, Format: Agy, Images: tr.Images}
		if items, err := none.Parse(line, nil); err != nil || len(items) != 0 {
			t.Errorf("%q: got %+v, %v", path, items, err)
		}
	}
}

// A picture is left out only for a path in the text the clients draw.
func TestAgyImagesNamedInText(t *testing.T) {
	tr, uploads, send := agyImageChat(t)
	dir := t.TempDir()
	shot := filepath.Join(dir, "shot.png")
	heic := filepath.Join(dir, "shot.heic")
	spaced := filepath.Join(dir, "my pictures", "shot.png")
	sent := filepath.Join(dir, "my data", "herdr", "uploads", "shot.png")
	for _, f := range []string{shot, heic, spaced, sent} {
		writeFile(t, f, "x")
	}
	pdf := strings.Replace(send(shot, filepath.Join(uploads, "a.jpg")), `"media":[`, `"media":[{"mime_type":"application/pdf","uri":"/a.pdf"},`, 1)
	for _, c := range []struct {
		line string
		want int
	}{
		{send(shot, filepath.Join(uploads, "a.jpg")), 0},
		{pdf, 0},
		{send(heic, filepath.Join(uploads, "a.jpg")), 0},
		{send(`"`+sent+`" look`, filepath.Join(uploads, "a.jpg")), 0},
		{send(`"`+spaced+`" look`, filepath.Join(uploads, "a.jpg")), 1},
		{send("file://"+shot, filepath.Join(uploads, "a.jpg")), 1},
		{send("https://host"+shot, filepath.Join(uploads, "a.jpg")), 1},
		{send("rel"+shot, filepath.Join(uploads, "a.jpg")), 1},
	} {
		items, err := tr.Parse([]byte(c.line), nil)
		if err != nil || len(items) != 1 || len(items[0].Images) != c.want {
			t.Errorf("%s: want %d pictures, got %+v, %v", c.line, c.want, items, err)
		}
	}
}
