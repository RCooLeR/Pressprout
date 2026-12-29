package httpserver

import (
	"context"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/address"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomEntry struct {
	Locale    string    `xml:"xml:lang,attr,omitempty"`
	ID        string    `xml:"id"`
	Title     string    `xml:"title"`
	Published string    `xml:"published"`
	Updated   string    `xml:"updated"`
	Link      atomLink  `xml:"link"`
	Summary   *atomText `xml:"summary,omitempty"`
	Content   *atomText `xml:"content,omitempty"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type atomFeed struct {
	XMLName  xml.Name    `xml:"feed"`
	XMLNS    string      `xml:"xmlns,attr"`
	Locale   string      `xml:"xml:lang,attr,omitempty"`
	ID       string      `xml:"id,omitempty"`
	Title    string      `xml:"title"`
	Subtitle string      `xml:"subtitle,omitempty"`
	Updated  string      `xml:"updated,omitempty"`
	Author   atomAuthor  `xml:"author"`
	Links    []atomLink  `xml:"link"`
	Entries  []atomEntry `xml:"entry"`
}

type rssGUID struct {
	IsPermalink bool   `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type rssItem struct {
	Title       string      `xml:"title"`
	Link        string      `xml:"link"`
	GUID        rssGUID     `xml:"guid"`
	PubDate     string      `xml:"pubDate"`
	Description string      `xml:"description,omitempty"`
	Content     *rssContent `xml:"content:encoded,omitempty"`
	*rssEventFields
}

type rssEventFields struct {
	StartDate        string  `xml:"start_date"`
	StartTime        string  `xml:"start_time"`
	Timezone         string  `xml:"timezone"`
	EndTime          string  `xml:"end_time"`
	Venue            *string `xml:"venue,omitempty"`
	Address          *string `xml:"address,omitempty"`
	City             *string `xml:"city,omitempty"`
	State            *string `xml:"state,omitempty"`
	ZIP              *string `xml:"zip,omitempty"`
	Country          *string `xml:"country,omitempty"`
	Language         string  `xml:"language"`
	Status           string  `xml:"status"`
	RegistrationLink string  `xml:"registration_link,omitempty"`
	Product          string  `xml:"product"`
	TrainingCategory string  `xml:"trainingcategory"`
}

func rssEventItem(meta *storage.WordPressEventFeedDetails, canonical string) *rssEventFields {
	if meta == nil {
		return nil
	}
	event := &rssEventFields{StartDate: meta.StartDate, StartTime: meta.StartTime, Timezone: meta.Timezone,
		EndTime: meta.EndTime, Language: meta.Language, Product: meta.Product, TrainingCategory: meta.TrainingCategory, Status: "closed"}
	if meta.Open {
		event.Status, event.RegistrationLink = "open", canonical
	}
	if venue := meta.Venue; venue != nil {
		event.Venue, event.Address, event.City = &venue.Name, &venue.Address, &venue.City
		event.State, event.ZIP, event.Country = &venue.State, &venue.ZIP, &venue.Country
	}
	return event
}

type rssContent struct {
	HTML string `xml:",chardata"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Language    string    `xml:"language,omitempty"`
	Items       []rssItem `xml:"item"`
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type syndicationReader interface {
	WalkPublicFeed(context.Context, uuid.UUID, uuid.UUID, string, func(string, storage.FeedEntry) error) error
}

type localizedSyndicationReader interface {
	WalkPublicFeedWithProfile(context.Context, uuid.UUID, uuid.UUID, string, func(storage.SiteProfile) error, func(string, storage.FeedEntry) error) error
}

type archiveFeedReader interface {
	WalkArchiveFeed(context.Context, uuid.UUID, uuid.UUID, string, string, string, func(storage.FeedMetadata) error, func(string, storage.FeedEntry) error) error
}

type feedEntries struct {
	scope     string
	origin    url.URL
	policy    address.Policy
	locale    string
	atom      bool
	atomSelf  string
	wordPress *wordPressFeed
	event     *wordPressEventFeed
	walk      func(func(string, storage.FeedMetadata) error, func(string, storage.FeedEntry) error) error
}

func (s feedEntries) legacy() bool { return s.wordPress != nil || s.event != nil }

// writeHeader runs once inside the reader's snapshot, even for a new site
// with no publications. Subscription identity comes from the URL or import.
func (s feedEntries) writeHeader(enc *xml.Encoder, capturedID string, meta storage.FeedMetadata) error {
	profile := meta.Profile
	title := profile.SiteTitle
	if title == "" {
		title = articleArchiveTitle(s.locale)
	}
	archive := gardenCollectionURL(s.origin, s.policy, s.locale, "archive"+s.scope)
	if s.scope != "" {
		namespace, key, _ := strings.Cut(strings.TrimPrefix(s.scope, "/"), "/")
		title += " · " + publicTypeLabel(s.locale, namespace, key, meta.TypeLabel)
	}
	if s.wordPress != nil {
		archive = s.wordPress.home.String()
	}
	if s.event != nil {
		title = "Events"
		archive = s.event.home.String()
	}
	type field struct {
		name  string
		value any
	}
	fields := make([]field, 0, 7)
	if s.atom {
		self := gardenCollectionURL(s.origin, s.policy, s.locale, "feed.atom"+s.scope)
		if !s.legacy() {
			fields = append(fields, field{"id", self})
			if s.atomSelf != "" {
				self = s.atomSelf
			}
		} else if s.wordPress != nil {
			self = archive + "feed/atom/"
		} else {
			self = s.event.atomSelf()
		}
		fields = append(fields, field{"title", title})
		if profile.Tagline != "" {
			fields = append(fields, field{"subtitle", profile.Tagline})
		}
		publisher := profile.SiteTitle
		if publisher == "" {
			publisher = "Editorial team"
		}
		fields = append(fields, field{"author", atomAuthor{publisher}}, field{"generator", "Pressprout"},
			field{"link", atomLink{Rel: "self", Href: self}}, field{"link", atomLink{Rel: "alternate", Href: archive}})
		if s.legacy() {
			fields = append(fields, field{"id", capturedID})
		}
	} else {
		description := profile.Tagline
		if description == "" {
			description = title
		}
		fields = append(fields, field{"title", title}, field{"link", archive}, field{"description", description})
		if s.locale != "" {
			fields = append(fields, field{"language", s.locale})
		}
	}
	for _, f := range fields {
		if err := enc.EncodeElement(f.value, xml.StartElement{Name: xml.Name{Local: f.name}}); err != nil {
			return err
		}
	}
	return nil
}

// MarshalXML writes each entry while its published revision is current in the
// storage snapshot. Atom permits feed-level metadata before or after entries,
// so its newest update can be calculated in the same pass.
func (s feedEntries) MarshalXML(enc *xml.Encoder, _ xml.StartElement) error {
	var updated time.Time
	begin := func(id string, meta storage.FeedMetadata) error {
		updated = meta.ChangedAt
		return s.writeHeader(enc, id, meta)
	}
	err := s.walk(begin, func(mode string, row storage.FeedEntry) error {
		link, ok := s.policy.PublicURL(s.origin, row.Path)
		if !ok {
			return errors.New("invalid canonical feed item")
		}
		if mode != storage.FeedContentLinks && mode != storage.FeedContentFull && mode != storage.FeedContentExcerpt {
			return errors.New("invalid syndication mode")
		}
		id := row.ContentID.URN()
		if s.legacy() {
			id = storage.WordPressNativeFeedID(row.ContentID)
		}
		if s.atom {
			when := row.UpdatedAt
			if when.IsZero() {
				when = row.PublishedAt
			}
			if when.After(updated) {
				updated = when
			}
			entry := atomEntry{ID: id, Title: row.Title, Link: atomLink{Rel: "alternate", Href: link.String()},
				Published: row.PublishedAt.UTC().Format(time.RFC3339), Updated: when.UTC().Format(time.RFC3339)}
			if s.legacy() {
				entry.Locale = row.Locale
				if row.AtomID != "" {
					entry.ID = row.AtomID
				}
			}
			if mode != storage.FeedContentLinks && row.Summary != "" {
				entry.Summary = &atomText{Type: "text", Text: row.Summary}
			}
			if mode == storage.FeedContentFull && row.Text != "" {
				entry.Content = &atomText{Type: "text", Text: row.Text}
			}
			return enc.EncodeElement(entry, xml.StartElement{Name: xml.Name{Local: "entry"}})
		}
		entry := rssItem{Title: row.Title, Link: link.String(), GUID: rssGUID{Value: id}, PubDate: row.PublishedAt.UTC().Format(time.RFC1123Z)}
		if s.legacy() && row.RSSGUID != "" {
			entry.GUID = rssGUID{Value: row.RSSGUID, IsPermalink: row.RSSPermalink}
		}
		if s.event != nil {
			entry.rssEventFields = rssEventItem(row.Event, link.String())
		}
		// RSS readers commonly interpret descriptions and content:encoded as
		// HTML after XML decoding. Escape editorial text for that second parser.
		if mode != storage.FeedContentLinks {
			entry.Description = html.EscapeString(row.Summary)
		}
		if mode == storage.FeedContentFull && row.Text != "" {
			entry.Content = &rssContent{HTML: feedHTML(row.Text)}
		}
		return enc.EncodeElement(entry, xml.StartElement{Name: xml.Name{Local: "item"}})
	})
	if err != nil || !s.atom {
		return err
	}
	if updated.IsZero() {
		updated = time.Unix(0, 0)
	}
	return enc.EncodeElement(updated.UTC().Format(time.RFC3339Nano), xml.StartElement{Name: xml.Name{Local: "updated"}})
}

func feedHTML(text string) string {
	var out strings.Builder
	for paragraph := range strings.SplitSeq(text, "\n\n") {
		out.WriteString("<p>")
		first := true
		for line := range strings.SplitSeq(paragraph, "\n") {
			if !first {
				out.WriteString("<br>")
			}
			first = false
			out.WriteString(html.EscapeString(line))
		}
		out.WriteString("</p>")
	}
	return out.String()
}

func writeArticleFeed(dst io.Writer, entries feedEntries) error {
	if _, err := io.WriteString(dst, xml.Header); err != nil {
		return err
	}
	encoder := xml.NewEncoder(dst)
	if entries.atom {
		return encoder.Encode(struct {
			XMLName xml.Name `xml:"feed"`
			XMLNS   string   `xml:"xmlns,attr"`
			Locale  string   `xml:"xml:lang,attr,omitempty"`
			Stream  feedEntries
		}{XMLNS: "http://www.w3.org/2005/Atom", Locale: entries.locale, Stream: entries})
	}
	type channel struct {
		Stream feedEntries
	}
	return encoder.Encode(struct {
		XMLName          xml.Name `xml:"rss"`
		Version          string   `xml:"version,attr"`
		ContentNamespace string   `xml:"xmlns:content,attr"`
		Channel          channel  `xml:"channel"`
	}{Version: "2.0", ContentNamespace: "http://purl.org/rss/1.0/modules/content/",
		Channel: channel{entries}})
}
