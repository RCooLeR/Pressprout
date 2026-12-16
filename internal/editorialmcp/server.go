// Package editorialmcp connects an MCP client to the article explicitly shared by an editor.
package editorialmcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/httpserver"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type articleConnection struct {
	base   *url.URL
	bearer string
	client *http.Client
}

type draft struct {
	ContentID      string    `json:"content_id"`
	Locale         string    `json:"locale"`
	Version        int64     `json:"version"`
	Revision       int64     `json:"revision"`
	ShareText      bool      `json:"share_text"`
	ShareSEO       bool      `json:"share_seo"`
	ShareMedia     bool      `json:"share_media"`
	ShareArtwork   bool      `json:"share_artwork,omitempty"`
	Title          *string   `json:"title,omitempty"`
	Paragraphs     *[]string `json:"paragraphs,omitempty"`
	SEODescription *string   `json:"seo_description,omitempty"`
	TextTruncated  bool      `json:"text_truncated"`
}

type mediaQuery struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"Use next_cursor from the previous page with the same filename prefix."`
	Prefix string `json:"prefix,omitempty" jsonschema:"Optional literal filename prefix for eligible cover images."`
}

type mediaPage struct {
	NextCursor string `json:"next_cursor,omitempty"`
	Items      []struct {
		VersionID string `json:"version_id"`
		Name      string `json:"name"`
	} `json:"items"`
}

type proposal struct {
	Paragraph              *string       `json:"paragraph,omitempty"`
	SEODescription         *string       `json:"seo_description,omitempty"`
	FeaturedImageVersionID *string       `json:"featured_image_version_id,omitempty"`
	ArtworkBrief           *artworkBrief `json:"artwork_brief,omitempty"`
}

type artworkBrief struct {
	Brief     string `json:"brief"`
	Placement string `json:"placement"`
}

type receipt struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// NewServer fixes the CMS authority and credential before the model sees any tools.
// Every call is checked by the CMS against the live editor session and article revision.
func NewServer(rawOrigin, token, version string) (*mcp.Server, error) {
	origin, err := httpserver.ParseOrigin(rawOrigin)
	if err != nil {
		return nil, errors.New("invalid CMS admin origin")
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(key) != 32 || base64.RawURLEncoding.EncodeToString(key) != token {
		return nil, errors.New("the token file must contain one article connection token")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if origin.Scheme == "http" {
		host := strings.ToLower(origin.Hostname())
		switch {
		case host == "localhost" || strings.HasSuffix(host, ".localhost"):
			// Keep the configured Host header so Pressprout selects its admin
			// origin. Resolve development aliases locally even without a hosts entry.
			dialer := &net.Dialer{Timeout: 5 * time.Second}
			transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				_, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort("localhost", port))
			}
		case net.ParseIP(host).IsLoopback():
		default:
			return nil, errors.New("the CMS admin origin requires HTTPS or a loopback HTTP address")
		}
		transport.Proxy = nil
	}
	conn := articleConnection{
		base: origin.JoinPath("/api/v1/external-editorial"), bearer: token,
		client: &http.Client{Transport: transport, Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: version}, &mcp.ServerOptions{
		Instructions: "Only work with the article and fields this editor shared. A proposal is reviewed in the publishing desk before any draft or public content changes.",
	})
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	mcp.AddTool(server, &mcp.Tool{Name: "read_draft", Description: "Read the shared context and permissions for the pinned article revision.", Annotations: readOnly}, conn.readDraft)
	mcp.AddTool(server, &mcp.Tool{Name: "list_cover_images", Description: "List eligible cover images when the editor shared the media library.", Annotations: readOnly}, conn.listMedia)
	allFields := sharedFields{Text: new(true), SEO: new(true), Media: new(true), Artwork: new(true)}
	mcp.AddTool(server, &mcp.Tool{Name: "submit_proposal", InputSchema: allFields.proposalSchema(),
		Description: "Send one proposal with shared fields for human review. Retrying the same proposal is safe.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: new(false), IdempotentHint: true, OpenWorldHint: new(false)}}, conn.submit)
	server.AddReceivingMiddleware(conn.scopeDiscovery)
	return server, nil
}

func (c articleConnection) readDraft(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, draft, error) {
	var d draft
	err := c.call(ctx, "draft", nil, nil, &d)
	if err == nil && (d.ContentID == "" || d.Locale == "" || d.Version < 1 || d.Revision < 1 ||
		d.ShareText != (d.Title != nil) || d.ShareText != (d.Paragraphs != nil) || d.ShareSEO != (d.SEODescription != nil)) {
		return nil, draft{}, errInvalidResponse
	}
	return nil, d, err
}

func (c articleConnection) listMedia(ctx context.Context, _ *mcp.CallToolRequest, in mediaQuery) (*mcp.CallToolResult, mediaPage, error) {
	var page mediaPage
	query := url.Values{}
	if in.Prefix != "" {
		query.Set("prefix", in.Prefix)
	}
	if in.Cursor != "" {
		query.Set("cursor", in.Cursor)
	}
	err := c.call(ctx, "media", query, nil, &page)
	if err == nil && page.Items == nil {
		return nil, mediaPage{}, errInvalidResponse
	}
	return nil, page, err
}

func (c articleConnection) submit(ctx context.Context, _ *mcp.CallToolRequest, in proposal) (*mcp.CallToolResult, receipt, error) {
	var out receipt
	if in.Paragraph == nil && in.SEODescription == nil && in.FeaturedImageVersionID == nil && in.ArtworkBrief == nil {
		return nil, out, errors.New("include at least one proposed change")
	}
	if artwork := in.ArtworkBrief; artwork != nil {
		if strings.TrimSpace(artwork.Brief) == "" || len(artwork.Brief) > storage.MaxEditorialMCPArtworkBriefBytes || !utf8.ValidString(artwork.Brief) ||
			strings.ContainsFunc(artwork.Brief, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
			return nil, out, errors.New("artwork brief must be nonblank text up to 4096 UTF-8 bytes")
		}
	}
	body, err := json.Marshal(in)
	if err == nil {
		err = c.call(ctx, "proposal", nil, body, &out)
	}
	if err == nil && (out.ID == "" || out.Status != "held_for_desk") {
		return nil, receipt{}, errInvalidResponse
	}
	return nil, out, err
}

var errInvalidResponse = errors.New("invalid editorial response from the CMS")

// Endpoints are fixed at registration. Return a bounded typed success response
// or a fixed error so neither credentials nor an upstream error page enter model context.
func (c articleConnection) call(ctx context.Context, endpoint string, query url.Values, body []byte, out any) error {
	target := c.base.JoinPath(endpoint)
	target.RawQuery = query.Encode()
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("could not prepare the editorial request")
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return errors.New("could not reach the configured CMS admin origin")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted:
		if (body == nil) != (resp.StatusCode == http.StatusOK) {
			return errInvalidResponse
		}
	case http.StatusUnauthorized, http.StatusNotFound:
		return errors.New("the article connection is unavailable; ask the editor to review it")
	case http.StatusForbidden:
		return errors.New("the editor has not shared access to this operation")
	case http.StatusConflict, http.StatusPreconditionFailed:
		return errors.New("the connection, draft or proposal changed; return to the publishing desk")
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return errors.New("the CMS rejected the selected fields or image")
	default:
		return errors.New("the CMS could not complete the editorial request")
	}
	const maxReply = 256 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil || len(data) > maxReply || json.Unmarshal(data, out) != nil {
		return errInvalidResponse
	}
	return nil
}
