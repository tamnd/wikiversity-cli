// Package wikiversity is the library behind the wv command line:
// the HTTP client, request shaping, and the typed data models for English Wikiversity.
//
// The MediaWiki API at https://en.wikiversity.org/w/api.php is open and requires no key.
// The Client here is the spine every command shares. It sets a real User-Agent,
// paces requests so a busy session stays polite, and retries the transient failures
// (429 and 5xx) that any public site throws under load.
package wikiversity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DefaultBaseURL is the English Wikiversity API base.
const DefaultBaseURL = "https://en.wikiversity.org"

// DefaultUserAgent identifies the client to Wikiversity.
const DefaultUserAgent = "wv/dev (+https://github.com/tamnd/wikiversity-cli)"

// Config holds constructor parameters.
type Config struct {
	BaseURL   string
	UserAgent string
	Rate      time.Duration
	Timeout   time.Duration
	Retries   int
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		BaseURL:   DefaultBaseURL,
		UserAgent: DefaultUserAgent,
		Rate:      200 * time.Millisecond,
		Timeout:   30 * time.Second,
		Retries:   5,
	}
}

// Client talks to Wikiversity over HTTP.
type Client struct {
	http      *http.Client
	userAgent string
	baseURL   string
	rate      time.Duration
	retries   int

	last time.Time
}

// NewClient returns a Client with the given config.
func NewClient(cfg Config) *Client {
	return &Client{
		http:      &http.Client{Timeout: cfg.Timeout},
		userAgent: cfg.UserAgent,
		baseURL:   strings.TrimRight(cfg.BaseURL, "/"),
		rate:      cfg.Rate,
		retries:   cfg.Retries,
	}
}

// apiURL builds the full API URL with common fixed params plus extra.
func (c *Client) apiURL(extra url.Values) string {
	v := url.Values{}
	v.Set("format", "json")
	v.Set("formatversion", "2")
	for k, vals := range extra {
		for _, val := range vals {
			v.Add(k, val)
		}
	}
	return c.baseURL + "/w/api.php?" + v.Encode()
}

// get fetches a URL with pacing and retries.
func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		body, retry, err := c.do(ctx, rawURL)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("get %s: %w", rawURL, lastErr)
}

func (c *Client) do(ctx context.Context, rawURL string) ([]byte, bool, error) {
	c.pace()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("http %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("http %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, true, err
	}
	return b, false, nil
}

func (c *Client) pace() {
	if c.rate <= 0 {
		return
	}
	if wait := c.rate - time.Since(c.last); wait > 0 {
		time.Sleep(wait)
	}
	c.last = time.Now()
}

func (c *Client) getJSON(ctx context.Context, rawURL string, v any) error {
	body, err := c.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", rawURL, err)
	}
	return nil
}

func backoff(attempt int) time.Duration {
	d := time.Duration(attempt) * 500 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

// pageURL returns the canonical Wikiversity URL for a page title.
func (c *Client) pageURL(title string) string {
	return c.baseURL + "/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
}

// ─── Search ──────────────────────────────────────────────────────────────────

// SearchResult is a record returned by the search command.
type SearchResult struct {
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	URL     string `json:"url"`
}

type mwSearchResp struct {
	Query struct {
		Search []struct {
			Title   string `json:"title"`
			Snippet string `json:"snippet"`
		} `json:"search"`
	} `json:"query"`
}

// Search searches Wikiversity pages matching query.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}
	v := url.Values{}
	v.Set("action", "query")
	v.Set("list", "search")
	v.Set("srsearch", query)
	v.Set("srlimit", fmt.Sprintf("%d", limit))

	var resp mwSearchResp
	if err := c.getJSON(ctx, c.apiURL(v), &resp); err != nil {
		return nil, err
	}

	out := make([]SearchResult, 0, len(resp.Query.Search))
	for _, s := range resp.Query.Search {
		out = append(out, SearchResult{
			Title:   s.Title,
			Snippet: stripWikiMarkup(s.Snippet),
			URL:     c.pageURL(s.Title),
		})
	}
	return out, nil
}

// ─── Page ─────────────────────────────────────────────────────────────────────

// Resource is a record for a Wikiversity page.
type Resource struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

type mwPageResp struct {
	Query struct {
		Pages []struct {
			Title    string `json:"title"`
			Missing  bool   `json:"missing"`
			Revisions []struct {
				Content string `json:"content"`
			} `json:"revisions"`
		} `json:"pages"`
	} `json:"query"`
}

// Page fetches the wikitext of a page and returns it as a Resource.
func (c *Client) Page(ctx context.Context, title string) (Resource, error) {
	v := url.Values{}
	v.Set("action", "query")
	v.Set("prop", "revisions")
	v.Set("rvprop", "content")
	v.Set("titles", title)

	var resp mwPageResp
	if err := c.getJSON(ctx, c.apiURL(v), &resp); err != nil {
		return Resource{}, err
	}

	if len(resp.Query.Pages) == 0 {
		return Resource{}, fmt.Errorf("page not found: %s", title)
	}
	p := resp.Query.Pages[0]
	if p.Missing {
		return Resource{}, fmt.Errorf("page not found: %s", title)
	}
	var content string
	if len(p.Revisions) > 0 {
		content = stripWikitext(p.Revisions[0].Content)
	}
	// truncate snippet for display
	snippet := content
	if len([]rune(snippet)) > 500 {
		rs := []rune(snippet)
		snippet = string(rs[:499]) + "..."
	}
	return Resource{
		Title:   p.Title,
		URL:     c.pageURL(p.Title),
		Snippet: snippet,
	}, nil
}

// ─── Random ───────────────────────────────────────────────────────────────────

type mwRandomResp struct {
	Query struct {
		Random []struct {
			Title string `json:"title"`
		} `json:"random"`
	} `json:"query"`
}

// Random returns limit random Wikiversity pages.
func (c *Client) Random(ctx context.Context, limit int) ([]Resource, error) {
	if limit <= 0 {
		limit = 5
	}
	v := url.Values{}
	v.Set("action", "query")
	v.Set("list", "random")
	v.Set("rnnamespace", "0")
	v.Set("rnlimit", fmt.Sprintf("%d", limit))

	var resp mwRandomResp
	if err := c.getJSON(ctx, c.apiURL(v), &resp); err != nil {
		return nil, err
	}

	out := make([]Resource, 0, len(resp.Query.Random))
	for _, r := range resp.Query.Random {
		out = append(out, Resource{
			Title:   r.Title,
			URL:     c.pageURL(r.Title),
			Snippet: "",
		})
	}
	return out, nil
}

// ─── List (category members) ──────────────────────────────────────────────────

type mwCategoryResp struct {
	Query struct {
		CategoryMembers []struct {
			Title string `json:"title"`
		} `json:"categorymembers"`
	} `json:"query"`
}

// ListCategory returns pages in a Wikiversity category.
func (c *Client) ListCategory(ctx context.Context, category string, limit int) ([]Resource, error) {
	if limit <= 0 {
		limit = 20
	}
	// normalize category prefix
	if !strings.HasPrefix(category, "Category:") {
		category = "Category:" + category
	}
	v := url.Values{}
	v.Set("action", "query")
	v.Set("list", "categorymembers")
	v.Set("cmtitle", category)
	v.Set("cmlimit", fmt.Sprintf("%d", limit))

	var resp mwCategoryResp
	if err := c.getJSON(ctx, c.apiURL(v), &resp); err != nil {
		return nil, err
	}

	out := make([]Resource, 0, len(resp.Query.CategoryMembers))
	for _, m := range resp.Query.CategoryMembers {
		out = append(out, Resource{
			Title:   m.Title,
			URL:     c.pageURL(m.Title),
			Snippet: "",
		})
	}
	return out, nil
}

// ─── Suggest ──────────────────────────────────────────────────────────────────

// Suggestion is a record returned by the suggest command.
type Suggestion struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// opensearch response: [query, [titles], [descriptions], [urls]]
type mwOpenSearch [4]json.RawMessage

// Suggest returns autocomplete suggestions for a prefix.
func (c *Client) Suggest(ctx context.Context, prefix string, limit int) ([]Suggestion, error) {
	if limit <= 0 {
		limit = 10
	}
	v := url.Values{}
	v.Set("action", "opensearch")
	v.Set("search", prefix)
	v.Set("limit", fmt.Sprintf("%d", limit))

	body, err := c.get(ctx, c.apiURL(v))
	if err != nil {
		return nil, err
	}

	// opensearch returns a 4-element JSON array: [query, titles[], descs[], urls[]]
	var arr []json.RawMessage
	if err := json.Unmarshal(body, &arr); err != nil {
		return nil, fmt.Errorf("decode opensearch: %w", err)
	}
	if len(arr) < 4 {
		return nil, nil
	}

	var titles []string
	var urls []string
	if err := json.Unmarshal(arr[1], &titles); err != nil {
		return nil, fmt.Errorf("decode titles: %w", err)
	}
	if err := json.Unmarshal(arr[3], &urls); err != nil {
		return nil, fmt.Errorf("decode urls: %w", err)
	}

	out := make([]Suggestion, 0, len(titles))
	for i, t := range titles {
		u := ""
		if i < len(urls) {
			u = urls[i]
		}
		if u == "" {
			u = c.pageURL(t)
		}
		out = append(out, Suggestion{Title: t, URL: u})
	}
	return out, nil
}

// ─── markup stripping ─────────────────────────────────────────────────────────

var (
	reHTMLTag    = regexp.MustCompile(`<[^>]+>`)
	reHTMLEntity = regexp.MustCompile(`&[a-zA-Z0-9#]+;`)
	reWikiLink   = regexp.MustCompile(`\[\[(?:[^|\]]*\|)?([^\]]+)\]\]`)
	reTemplate   = regexp.MustCompile(`\{\{[^}]*\}\}`)
	reHeading    = regexp.MustCompile(`(?m)^={1,6}([^=]+)={1,6}`)
	reFile       = regexp.MustCompile(`(?i)\[\[(?:File|Image):[^\]]+\]\]`)
	reRef        = regexp.MustCompile(`(?s)<ref[^>]*>.*?</ref>`)
	reMultiSpace = regexp.MustCompile(`[ \t]+`)
	reMultiNL    = regexp.MustCompile(`\n{3,}`)
)

// stripWikiMarkup strips HTML tags and entities from MediaWiki search snippets.
func stripWikiMarkup(s string) string {
	s = reHTMLTag.ReplaceAllString(s, "")
	s = reHTMLEntity.ReplaceAllStringFunc(s, decodeEntity)
	return strings.TrimSpace(s)
}

// stripWikitext converts wikitext to plain readable text.
func stripWikitext(s string) string {
	s = reRef.ReplaceAllString(s, "")
	s = reFile.ReplaceAllString(s, "")
	s = reTemplate.ReplaceAllString(s, "")
	s = reWikiLink.ReplaceAllString(s, "$1")
	s = reHeading.ReplaceAllString(s, "\n$1\n")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = reHTMLEntity.ReplaceAllStringFunc(s, decodeEntity)
	// strip wiki bold/italic markers
	s = strings.ReplaceAll(s, "'''", "")
	s = strings.ReplaceAll(s, "''", "")
	s = reMultiSpace.ReplaceAllString(s, " ")
	s = reMultiNL.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

func decodeEntity(e string) string {
	switch e {
	case "&amp;":
		return "&"
	case "&lt;":
		return "<"
	case "&gt;":
		return ">"
	case "&quot;":
		return `"`
	case "&#39;", "&apos;":
		return "'"
	case "&nbsp;":
		return " "
	}
	return e
}
