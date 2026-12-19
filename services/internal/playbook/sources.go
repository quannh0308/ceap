package playbook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	CopyDir       = "sources"
	MaxAge        = 365 * 24 * time.Hour
	FetchTimeout  = 25 * time.Second
	UserAgent     = "Mozilla/5.0 (X11; Linux x86_64) ceap-linkcheck"
	excerptMargin = 600
	maxPageBytes  = 8 << 20
)

// Copy is the stored copy of one source page: the excerpts around its quotes and the hash of the whole page text, so
// the link check runs without the network.
type Copy struct {
	URL      string   `json:"url"`
	Fetched  string   `json:"fetched"`
	SHA256   string   `json:"sha256"`
	Length   int      `json:"length"`
	Excerpts []string `json:"excerpts"`
}

var (
	dropBlocks = regexp.MustCompile(`(?is)<(script|style|noscript|template)\b[^>]*>.*?</(script|style|noscript|template)>`)
	blockTags  = regexp.MustCompile(`(?i)</?(p|div|li|ul|ol|br|h[1-6]|tr|td|th|table|section|article|header|footer|nav|main|aside|blockquote|pre|dt|dd|dl|figure|figcaption|hr|option|select|form|body|html|head|title|meta|link)\b[^>]*>`)
	anyTag     = regexp.MustCompile(`(?s)<[^>]+>`)
	spaces     = regexp.MustCompile(`\s+`)
	plainChars = strings.NewReplacer("\u2018", "'", "\u2019", "'", "\u201c", `"`, "\u201d", `"`, "\u2013", "-", "\u2014", "-", "\u00a0", " ")
)

// PageText is the visible text of an HTML page: no scripts or tags, entities read, plain quotes and one space.
func PageText(page string) string {
	t := dropBlocks.ReplaceAllString(page, " ")
	t = blockTags.ReplaceAllString(t, " ")
	t = anyTag.ReplaceAllString(t, "")
	t = plainChars.Replace(html.UnescapeString(t))
	return strings.TrimSpace(spaces.ReplaceAllString(t, " "))
}

// Fetch reads a source page with curl, whose TLS some page hosts accept where they refuse Go's, and returns its text;
// without curl it reads the page with the client.
func Fetch(ctx context.Context, client *http.Client, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	read := readWithClient
	if curl, err := exec.LookPath("curl"); err == nil && client == http.DefaultClient {
		read = func(ctx context.Context, _ *http.Client, url string) ([]byte, error) {
			return readWithCurl(ctx, curl, url)
		}
	}
	body, err := read(ctx, client, url)
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", url, err)
	}
	return PageText(string(body)), nil
}

func readWithCurl(ctx context.Context, curl, url string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, curl, "-sSL", "--fail", "--max-filesize", strconv.Itoa(maxPageBytes), "-A", UserAgent, "--", url).Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func readWithClient(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
}

// CopyName is the file of a source's stored copy.
func CopyName(url string) string {
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:6]) + ".json"
}

// NewCopy keeps the text around each quote; it fails when a quote is not on the page.
func NewCopy(url, text string, quotes []string, at time.Time) (Copy, error) {
	sum := sha256.Sum256([]byte(text))
	c := Copy{URL: url, Fetched: at.UTC().Format(ReadDate), SHA256: hex.EncodeToString(sum[:]), Length: len(text)}
	for _, q := range quotes {
		i := strings.Index(text, q)
		if i < 0 {
			return Copy{}, fmt.Errorf("%s no longer says %q", url, q)
		}
		c.Excerpts = append(c.Excerpts, excerpt(text, i, len(q)))
	}
	return c, nil
}

func excerpt(text string, at, n int) string {
	from, to := max(0, at-excerptMargin), min(len(text), at+n+excerptMargin)
	for from > 0 && !isStart(text[from]) {
		from--
	}
	for to < len(text) && !isStart(text[to]) {
		to++
	}
	return text[from:to]
}

func isStart(b byte) bool { return b < 0x80 || b >= 0xC0 }

// Holds says whether the stored copy holds the quote.
func (c Copy) Holds(quote string) bool {
	return slices.ContainsFunc(c.Excerpts, func(e string) bool { return strings.Contains(e, quote) })
}

// ReadCopy reads a stored copy from a directory.
func ReadCopy(dir, url string) (Copy, error) {
	raw, err := os.ReadFile(filepath.Join(dir, CopyName(url)))
	if err != nil {
		return Copy{}, err
	}
	var c Copy
	if err := json.Unmarshal(raw, &c); err != nil {
		return Copy{}, fmt.Errorf("read the copy of %s: %w", url, err)
	}
	return c, nil
}

// WriteCopy stores a copy in a directory.
func WriteCopy(dir string, c Copy) error {
	body, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, CopyName(c.URL)), append(body, '\n'), 0o644)
}

// QuotesByURL groups the quotes of all domains by source page, in URL order.
func QuotesByURL(domains []Domain) (urls []string, quotes map[string][]string) {
	quotes = map[string][]string{}
	for i := range domains {
		for _, s := range domains[i].AllSources() {
			if !slices.Contains(quotes[s.URL], s.Quote) {
				quotes[s.URL] = append(quotes[s.URL], s.Quote)
			}
		}
	}
	for u := range quotes {
		urls = append(urls, u)
	}
	slices.Sort(urls)
	return urls, quotes
}

// Stale says why a source's read date fails the link check: unreadable, in the future, or older than MaxAge.
func Stale(read string, now time.Time) string {
	at, err := time.Parse(ReadDate, read)
	switch {
	case err != nil:
		return fmt.Sprintf("read date %q is not a date", read)
	case at.After(now):
		return fmt.Sprintf("read date %s is in the future", read)
	case now.Sub(at) > MaxAge:
		return fmt.Sprintf("read date %s is older than 12 months", read)
	}
	return ""
}

// SetReadDate writes a new read date on every source of the URL in one playbook file's text.
func SetReadDate(file, url, read string) string {
	lines := strings.Split(file, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if strings.TrimSpace(lines[i]) != "url: "+url && strings.TrimSpace(lines[i]) != "- url: "+url {
			continue
		}
		next := lines[i+1]
		if key := strings.Index(next, "read: "); key >= 0 {
			lines[i+1] = next[:key] + `read: "` + read + `"`
		}
	}
	return strings.Join(lines, "\n")
}
