package webpage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	readability "github.com/go-shiori/go-readability"
	"github.com/ngelik/ttsbuddy-cli/internal/units"
	"golang.org/x/net/html"
)

const (
	maxHTMLBytes         = 6 * 1024 * 1024
	maxArticleUTF16Units = 500_000
	minReadableRunes     = 40
	fetchTimeout         = 20 * time.Second
	maxRedirects         = 5
)

// Reserved destinations in addition to the private, local, multicast and
// unspecified addresses matched by netip below. Reject mapped IPv4 as well.
var privateWebPrefixes = func() []netip.Prefix {
	var ranges []netip.Prefix
	for _, cidr := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.31.196.0/24", "192.52.193.0/24",
		"192.88.99.0/24", "192.175.48.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "100:0:0:1::/64",
		"2001::/23", "2001:db8::/32", "2002::/16", "2620:4f:8000::/48", "3fff::/20", "5f00::/16",
	} {
		ranges = append(ranges, netip.MustParsePrefix(cidr))
	}
	return ranges
}()

// Article is readable webpage content ready to submit for TTS.
type Article struct{ URL, Title, Text string }

type fetchOptions struct {
	allowInitialPrivateNetwork bool
}

// FetchArticle fetches a public HTTP(S) page and extracts readable article text.
func FetchArticle(ctx context.Context, rawURL, version string) (*Article, error) {
	return fetchArticle(ctx, rawURL, version, fetchOptions{})
}

func fetchArticle(ctx context.Context, rawURL, version string, opts fetchOptions) (*Article, error) {
	parsed, err := validateURL(rawURL)
	if err == nil && !opts.allowInitialPrivateNetwork {
		err = validateWebDestination(ctx, parsed, false)
	}
	if err != nil {
		return nil, err
	}

	return fetchArticleWithClient(ctx, newWebClient(opts.allowInitialPrivateNetwork), parsed, version)
}

func fetchArticleWithClient(ctx context.Context, client *http.Client, parsed *url.URL, version string) (*Article, error) {
	if client == nil {
		client = newWebClient(false)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("creating webpage request: %w", err)
	}
	req.Header.Set("User-Agent", "ttsbuddy-cli/"+version)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching webpage: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("webpage returned status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.Contains(strings.ToLower(ct), "html") {
		return nil, fmt.Errorf("webpage content type %q is not HTML", ct)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading webpage: %w", err)
	}
	if len(data) > maxHTMLBytes {
		return nil, fmt.Errorf("webpage HTML exceeds %dMB limit", maxHTMLBytes/1024/1024)
	}

	finalURL, raw := resp.Request.URL, string(data)
	title, text := fallbackHTMLText(raw)
	if article, e := readability.FromReader(strings.NewReader(raw), finalURL); e == nil {
		title = cmp.Or(title, strings.TrimSpace(article.Title))
		if body := cleanText(article.TextContent); countRunes(body) >= minReadableRunes {
			text = body
		}
	}
	if err := ValidateText(text); err != nil {
		return nil, err
	}
	return &Article{URL: finalURL.String(), Title: cmp.Or(title, finalURL.Hostname()), Text: text}, nil
}

// ValidateText checks the same UTF-16 limit at extraction and submission.
func ValidateText(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("no readable text found on webpage")
	}
	if n := units.UTF16Units(text); n > maxArticleUTF16Units {
		return fmt.Errorf("webpage text exceeds 500,000 UTF-16 code units (%d units)", n)
	}
	return nil
}

func newWebClient(allowPrivateDial bool) *http.Client {
	client := &http.Client{
		Timeout: fetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects while fetching webpage")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirected to unsupported URL scheme %q; use http or https", req.URL.Scheme)
			}
			return validateWebDestination(req.Context(), req.URL, false)
		},
	}
	if allowPrivateDial {
		return client
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy, transport.DialTLSContext = nil, nil
	dial := transport.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := publicWebIPs(ctx, host, false)
		if err != nil {
			return nil, err
		}
		// Dial only the vetted addresses, never re-resolve the hostname.
		for _, ip := range ips {
			var conn net.Conn
			conn, err = dial(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
		return nil, err
	}

	client.Transport = transport
	return client
}

func validateWebDestination(ctx context.Context, u *url.URL, allowPrivate bool) error {
	if u == nil || u.Host == "" {
		return errors.New("invalid webpage URL")
	}
	_, err := publicWebIPs(ctx, u.Hostname(), allowPrivate)
	return err
}

func publicWebIPs(ctx context.Context, host string, allowPrivate bool) ([]netip.Addr, error) {
	if host == "" {
		return nil, errors.New("invalid webpage URL")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if !allowPrivate && isPrivateWebAddr(addr) {
			return nil, fmt.Errorf("webpage destination is a private network address: %s", addr)
		}
		return []netip.Addr{addr}, nil
	}

	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolving webpage host %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolving webpage host %q: no IP addresses", host)
	}
	for _, ip := range ips {
		if !allowPrivate && isPrivateWebAddr(ip) {
			return nil, fmt.Errorf("webpage destination resolves to private network address: %s", ip)
		}
	}
	return ips, nil
}

func isPrivateWebAddr(addr netip.Addr) bool {
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, prefix := range privateWebPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func validateURL(rawURL string) (*url.URL, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("webpage URL is required")
	}
	parsed, err := url.Parse(rawURL)
	if err == nil && parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported webpage URL scheme %q; use http or https", parsed.Scheme)
	}
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("invalid webpage URL: %s", rawURL)
	}
	return parsed, nil
}

func fallbackHTMLText(rawHTML string) (string, string) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return "", ""
	}

	var h1, title, text strings.Builder
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, skip bool) {
		switch n.Type {
		case html.ElementNode:
			switch strings.ToLower(n.Data) {
			case "script", "style", "noscript", "svg", "canvas", "iframe", "nav", "footer", "header":
				skip = true
			case "h1":
				h1.WriteString(nodeText(n) + " ")
			case "title":
				title.WriteString(nodeText(n) + " ")
			}
		case html.TextNode:
			if !skip {
				text.WriteString(n.Data)
				text.WriteByte(' ')
			}
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, skip)
		}
	}
	walk(doc, false)
	heading := cmp.Or(cleanText(h1.String()), cleanText(title.String()))
	return heading, cleanText(text.String())
}

func nodeText(n *html.Node) string {
	var parts []string
	appendText := func(node *html.Node) {
		if node.Type == html.TextNode {
			if s := strings.TrimSpace(node.Data); s != "" {
				parts = append(parts, s)
			}
		}
	}
	appendText(n)
	for node := range n.Descendants() {
		appendText(node)
	}
	return strings.Join(parts, " ")
}

func cleanText(value string) string { return strings.Join(strings.Fields(value), " ") }
func countRunes(value string) int   { return utf8.RuneCountInString(value) }
