package importer

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

const atomNamespace = "http://www.w3.org/2005/Atom"

type WordPressFeedReceipt struct {
	RSSEntries       int `json:"rss_entries"`
	AtomEntries      int `json:"atom_entries"`
	MatchedPosts     int `json:"matched_posts"`
	SkippedProtected int `json:"skipped_password_protected"`
}

type capturedFeedEntry struct {
	key       string
	id        string
	permalink bool
}

// ReadWordPressFeeds joins two captures of the same window through WXR item
// links. Entries in either capture without a unique WXR match fail the import.
func ReadWordPressFeeds(ctx context.Context, wxr, rss, atom io.Reader) (string, []storage.WordPressFeedIdentity, WordPressFeedReceipt, error) {
	return readWordPressTypedFeeds(ctx, wxr, rss, atom, "post", "Post")
}

// ReadWordPressEventFeeds captures only Event identities. Source extensions
// are skipped; the destination derives extensions from reviewed public fields.
func ReadWordPressEventFeeds(ctx context.Context, wxr, rss, atom io.Reader) (string, []storage.WordPressFeedIdentity, WordPressFeedReceipt, error) {
	return readWordPressTypedFeeds(ctx, wxr, rss, atom, "event", "Event")
}

func readWordPressTypedFeeds(ctx context.Context, wxr, rss, atom io.Reader, kind, label string) (string, []storage.WordPressFeedIdentity, WordPressFeedReceipt, error) {
	var receipt WordPressFeedReceipt
	rssEntries, err := readWordPressRSS(ctx, rss)
	if err != nil {
		return "", nil, receipt, fmt.Errorf("RSS snapshot: %w", err)
	}
	feedID, atomEntries, err := readWordPressAtom(ctx, atom)
	if err != nil {
		return "", nil, receipt, fmt.Errorf("Atom snapshot: %w", err)
	}
	receipt.RSSEntries = len(rssEntries)
	receipt.AtomEntries = len(atomEntries)
	if len(rssEntries) != len(atomEntries) {
		return "", nil, receipt, errors.New("RSS and Atom captures must contain the same post permalink set")
	}
	atomByLink := make(map[string]string, len(atomEntries))
	for _, entry := range atomEntries {
		atomByLink[entry.key] = entry.id
	}
	for i, entry := range rssEntries {
		if _, found := atomByLink[entry.key]; !found {
			return "", nil, receipt, fmt.Errorf("RSS item %d permalink is missing from the Atom capture", i+1)
		}
	}
	posts, err := readWordPressFeedWXR(ctx, wxr, atomByLink)
	if err != nil {
		return "", nil, receipt, fmt.Errorf("WXR: %w", err)
	}

	items := make([]storage.WordPressFeedIdentity, 0, len(rssEntries))
	for i, entry := range rssEntries {
		post, found := posts[entry.key]
		if !found {
			return "", nil, receipt, fmt.Errorf("RSS item %d has no matching WXR permalink", i+1)
		}
		if post.kind != kind || post.status != "publish" {
			return "", nil, receipt, fmt.Errorf("RSS item %d matches WXR post ID %d, which is outside the published %s feed", i+1, post.id, label)
		}
		if post.protected {
			receipt.SkippedProtected++
			continue
		}
		items = append(items, storage.WordPressFeedIdentity{
			ExternalID: post.id, RSSGUID: entry.id, RSSPermalink: entry.permalink, AtomID: atomByLink[entry.key],
		})
	}
	receipt.MatchedPosts = len(items)
	return feedID, items, receipt, nil
}

type capturedFeedEntries struct {
	items []capturedFeedEntry
	keys  map[string]struct{}
	ids   map[string]struct{}
}

func (entries *capturedFeedEntries) read(read func() (capturedFeedEntry, error)) error {
	if len(entries.items) >= maxFeedEntries {
		return errFeedXMLLimit
	}
	entry, err := read()
	if err == nil {
		err = entries.add(entry)
	}
	if err != nil {
		return fmt.Errorf("entry %d: %w", len(entries.items)+1, err)
	}
	return nil
}

func (entries *capturedFeedEntries) add(entry capturedFeedEntry) error {
	if _, duplicate := entries.keys[entry.key]; duplicate {
		return errors.New("repeated post permalink")
	}
	if _, duplicate := entries.ids[entry.id]; duplicate {
		return errors.New("repeated entry identity")
	}
	entries.keys[entry.key] = struct{}{}
	entries.ids[entry.id] = struct{}{}
	entries.items = append(entries.items, entry)
	return nil
}

func newCapturedFeedEntries() capturedFeedEntries {
	return capturedFeedEntries{keys: make(map[string]struct{}), ids: make(map[string]struct{})}
}

func readWordPressRSS(ctx context.Context, file io.Reader) ([]capturedFeedEntry, error) {
	entries := newCapturedFeedEntries()
	err := readFeedXML(ctx, file, maxFeedSnapshotBytes, xml.Name{Local: "rss"}, func(r *feedXML, root xml.StartElement) error {
		return readRSSChannel(r, root, func(element xml.StartElement) error {
			switch {
			case element.Name == (xml.Name{Local: "item"}):
				return entries.read(func() (capturedFeedEntry, error) { return readWordPressRSSEntry(r) })
			case element.Name == (xml.Name{Local: "channel"}):
				return errFeedXML
			case canonicalWXRNamespace(element.Name.Space) == wordpressNamespace && element.Name.Local == "wxr_version":
				return errors.New("expected a captured RSS feed rather than a WXR export")
			default:
				return r.skip()
			}
		})
	})
	return entries.items, err
}

func readWordPressRSSEntry(r *feedXML) (capturedFeedEntry, error) {
	fields := make(map[xml.Name]string, 2)
	linkName, guidName := xml.Name{Local: "link"}, xml.Name{Local: "guid"}
	permalink := true
	err := r.children(func(element xml.StartElement) error {
		switch element.Name {
		case linkName:
			return readFeedField(r, fields, linkName)
		case guidName:
			if value, present := feedXMLAttribute(element, "isPermaLink"); present {
				switch value {
				case "true", "false":
					permalink = value == "true"
				default:
					return errors.New("invalid RSS isPermaLink value")
				}
			}
			return readFeedField(r, fields, guidName)
		case xml.Name{Local: "item"}:
			return errFeedXML
		default:
			return r.skip()
		}
	})
	if err != nil {
		return capturedFeedEntry{}, err
	}
	key, err := feedPermalinkKey(fields[linkName])
	if err != nil {
		return capturedFeedEntry{}, err
	}
	id := fields[guidName]
	if !storage.ValidWordPressRSSGUID(id) {
		return capturedFeedEntry{}, errors.New("missing or invalid RSS GUID")
	}
	return capturedFeedEntry{key: key, id: id, permalink: permalink}, nil
}

func readWordPressAtom(ctx context.Context, file io.Reader) (string, []capturedFeedEntry, error) {
	var id string
	entries := newCapturedFeedEntries()
	err := readFeedXML(ctx, file, maxFeedSnapshotBytes, xml.Name{Space: atomNamespace, Local: "feed"}, func(r *feedXML, _ xml.StartElement) error {
		fields := make(map[xml.Name]string, 1)
		idName := xml.Name{Space: atomNamespace, Local: "id"}
		err := r.children(func(element xml.StartElement) error {
			switch element.Name {
			case idName:
				return readFeedField(r, fields, idName)
			case xml.Name{Space: atomNamespace, Local: "entry"}:
				return entries.read(func() (capturedFeedEntry, error) { return readWordPressAtomEntry(r) })
			case xml.Name{Space: atomNamespace, Local: "feed"}:
				return errFeedXML
			default:
				return r.skip()
			}
		})
		if err != nil {
			return err
		}
		id = fields[idName]
		if !storage.ValidWordPressAtomID(id) {
			return errors.New("missing or invalid Atom feed ID")
		}
		if _, duplicate := entries.ids[id]; duplicate {
			return errors.New("Atom feed and entry share an ID")
		}
		return nil
	})
	return id, entries.items, err
}

func readWordPressAtomEntry(r *feedXML) (capturedFeedEntry, error) {
	fields := make(map[xml.Name]string, 1)
	idName := xml.Name{Space: atomNamespace, Local: "id"}
	var link string
	var hasLink bool
	err := r.children(func(element xml.StartElement) error {
		switch element.Name {
		case idName:
			return readFeedField(r, fields, idName)
		case xml.Name{Space: atomNamespace, Local: "entry"}:
			return errFeedXML
		case xml.Name{Space: atomNamespace, Local: "link"}:
			rel, present := feedXMLAttribute(element, "rel")
			if !present || rel == "alternate" {
				if hasLink {
					return errors.New("repeated alternate Atom link")
				}
				hasLink = true
				link, _ = feedXMLAttribute(element, "href")
			}
			return r.children(func(xml.StartElement) error { return errFeedXML })
		default:
			return r.skip()
		}
	})
	if err != nil {
		return capturedFeedEntry{}, err
	}
	key, err := feedPermalinkKey(link)
	if err != nil {
		return capturedFeedEntry{}, err
	}
	id := fields[idName]
	if !storage.ValidWordPressAtomID(id) {
		return capturedFeedEntry{}, errors.New("missing or invalid Atom entry ID")
	}
	return capturedFeedEntry{key: key, id: id}, nil
}
