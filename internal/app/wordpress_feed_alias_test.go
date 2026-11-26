package app

import (
	"net/url"
	"testing"
)

func TestWordPressCommentFeedAlias(t *testing.T) {
	for _, tc := range []struct {
		target string
		match  bool
	}{
		{"/comments/feed/", true}, {"/comments/feed", true}, {"/comments/feed/rss2/", true},
		{"/comments/rss2", true}, {"/index.php/comments/feed/", true},
		{"/?feed=comments-rss2", true}, {"/index.php?feed=comments-rss2", true},
		{"/?feed=comments-rss2&p=10", false}, {"/?p=10&feed=comments-rss2", false},
		{"/?feed=comments-atom", false}, {"/comments/feed/atom/", false},
		{"/en/guide/feed/", false}, {"/comments/feed/?", false}, {"/comments/feed//", false},
		{"/comments/%66eed/", false}, {"/index.php//comments/feed", false},
		{"/other?feed=comments-rss2", false}, {"/?feed=comments-rss2&feed=rss2", false},
	} {
		target, err := url.ParseRequestURI(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := wordpressCommentFeedAlias(target); got != tc.match {
			t.Errorf("wordpressCommentFeedAlias(%q) = %v, want %v", tc.target, got, tc.match)
		}
	}
}
