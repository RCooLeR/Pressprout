package readingservice

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"testing"
)

func TestReadingInputNativeOmissionAndClearing(t *testing.T) {
	var input Input
	if err := jsonv2.Unmarshal([]byte(`{"default_locale":"en","locales":[{"locale":"en","posts_page_id":null,"site_title":""}]}`), &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	change, err := input.Change()
	if err != nil {
		t.Fatal(err)
	}
	entry := change.Locales[0]
	if change.PostsPerPage != nil || change.FeedItems != nil || change.FeedContent != nil || entry.ContentID != nil || !entry.SetPostsPage || entry.PostsPageID != nil || entry.SiteTitle == nil || *entry.SiteTitle != "" || entry.Tagline != nil {
		t.Fatal("native omitted/preserve/null/clear distinctions changed")
	}
	for _, tc := range []struct {
		raw  string
		want error
	}{
		{`{"default_locale":"en","locales":null}`, ErrInput},
		{`{"default_locale":"en","locales":[null]}`, ErrInput},
		{`{"default_locale":"en","locales":[{"locale":"en","content_id":null}]}`, ErrInput},
		{`{"default_locale":"en","locales":[{"locale":"en","posts_page_id":"00000000-0000-0000-0000-000000000000"}]}`, ErrInput},
		{`{"default_locale":"en","locales":[{"locale":"en","site_title":null}]}`, ErrInput},
		{`{"default_locale":"en","locales":[{"locale":"en"}],"feed_content":null}`, ErrInput},
	} {
		var value Input
		if err := json.Unmarshal([]byte(tc.raw), &value); err != nil {
			t.Fatal(err)
		}
		if _, err := value.Change(); !errors.Is(err, tc.want) {
			t.Fatal("invalid native input accepted", tc.raw, err)
		}
	}
}
