// Package analytics counts public page views and site searches for the
// site's own statistics without cookies or visitor data.
//
// The public handler reports each answered article page and search; this
// package drops requests that must not be counted (Do Not Track, Global
// Privacy Control, prefetches, bots), reduces the referrer to a host name,
// normalizes search terms, and adds the counts to daily totals in memory. A
// Recorder writes them every 15 seconds. No IP address, user agent, cookie or
// full URL is stored.
package analytics

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type decision int

const (
	counted decision = iota
	// skipped requests are not counted anywhere.
	skipped
	// bot requests only increase the day's filtered-bot counter.
	bot
)

const (
	exclusionNone          = ""
	exclusionStaff         = "staff"
	exclusionBrowserCookie = "browser_cookie"
	exclusionIP            = "ip"
	exclusionPrivacy       = "privacy"
	exclusionPrefetch      = "prefetch"
)

// Tokens found in the user agents of crawlers, link previews, feed readers,
// monitors, command-line clients and automated browsers.
var botTokens = []string{
	"bot", "crawl", "spider", "slurp", "fetch", "http", "preview", "headless", "lighthouse", "pagespeed", "phantomjs",
	"facebookexternalhit", "embedly", "whatsapp", "telegram", "discord", "slack", "skype", "vkshare", "pinterest", "feed",
	"rss", "archive", "scan", "monitor", "check", "curl", "wget", "python", "java/", "okhttp", "axios", "selenium",
	"puppeteer", "playwright", "cypress",
}

// classify decides whether a request that produced a page counts as a view.
// The user agent is read here and never kept.
func classify(r *http.Request) decision {
	verdict, _ := classifyRequest(r, IsExcludedIP(r.Context()))
	return verdict
}

func classifyRequest(r *http.Request, excludedIP bool) (decision, string) {
	if r == nil || r.Method != http.MethodGet {
		return skipped, exclusionNone
	}
	if HasStaffCredentials(r) {
		return skipped, exclusionStaff
	}
	if HasNoTrackCookie(r) {
		return skipped, exclusionBrowserCookie
	}
	if excludedIP {
		return skipped, exclusionIP
	}
	if r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1" {
		return skipped, exclusionPrivacy
	}
	if prefetch(r) {
		return skipped, exclusionPrefetch
	}
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "document" {
		return skipped, exclusionPrefetch
	}
	if !hasBrowserAgent(r) || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return bot, exclusionNone
	}
	return counted, exclusionNone
}

// AllowsEvent applies the same browser exclusions to a first-party event
// POST as to a page navigation, without requiring a document fetch.
func AllowsEvent(r *http.Request) bool {
	return !HasStaffCredentials(r) && !HasNoTrackCookie(r) && !IsExcludedIP(r.Context()) &&
		r.Header.Get("DNT") != "1" && r.Header.Get("Sec-GPC") != "1" && !prefetch(r) && hasBrowserAgent(r)
}

func hasBrowserAgent(r *http.Request) bool {
	if !strings.HasPrefix(r.UserAgent(), "Mozilla/") {
		return false
	}
	agent := strings.ToLower(r.UserAgent())
	for _, token := range botTokens {
		if strings.Contains(agent, token) {
			return false
		}
	}
	return true
}

func prefetch(r *http.Request) bool {
	for _, name := range []string{"Sec-Purpose", "Purpose", "X-Purpose", "X-Moz"} {
		value := strings.ToLower(r.Header.Get(name))
		if strings.Contains(value, "prefetch") || strings.Contains(value, "prerender") || strings.Contains(value, "preview") {
			return true
		}
	}
	return false
}

type source int

const (
	direct source = iota
	internal
	external
)

// referrer reduces the Referer header to a host name. ownHost is the public
// origin's host name (no port); a link from it, with or without "www.", is
// internal. An external referrer whose host cannot be stored returns an empty
// host.
func referrer(r *http.Request, ownHost string) (source, string) {
	raw := r.Header.Get("Referer")
	if raw == "" {
		return direct, ""
	}
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != "http" && link.Scheme != "https" || link.Host == "" {
		return direct, ""
	}
	host := strings.TrimPrefix(strings.ToLower(link.Hostname()), "www.")
	if host == strings.TrimPrefix(strings.ToLower(ownHost), "www.") {
		return internal, ""
	}
	if !storage.ValidAnalyticsHost(host) {
		return external, ""
	}
	return external, host
}

// Referrer categories in the reports. Direct views (no referrer) are their own line.
const (
	ReferrerSearch = "search"
	ReferrerSocial = "social"
	ReferrerOther  = "other"
)

// Search engines and social networks by referrer host (lower case, without
// "www."). A listed domain matches itself and its subdomains; brand hosts match exactly
// so unrelated services such as mail.google.com stay separate.
var (
	searchDomains = []string{"bing.com", "duckduckgo.com", "search.yahoo.com", "baidu.com", "ecosia.org", "qwant.com", "startpage.com",
		"search.brave.com", "kagi.com", "ask.com", "search.aol.com", "search.naver.com", "seznam.cz", "sogou.com", "mojeek.com", "ya.ru"}
	searchHosts = []string{
		"google.com", "google.co.uk", "google.com.ua", "google.de", "google.fr", "google.es", "google.it", "google.pl", "google.ca",
		"google.com.au", "google.co.nz", "google.co.jp", "google.co.in", "google.com.br", "google.com.mx", "google.com.tr",
		"google.nl", "google.be", "google.ch", "google.at", "google.cz", "google.se", "google.no", "google.dk", "google.fi",
		"google.pt", "google.ie", "google.ro", "google.ru", "google.co.za", "google.co.kr", "google.com.tw", "google.com.hk",
		"yandex.com", "yandex.ru", "yandex.ua", "yandex.by", "yandex.kz", "yandex.com.tr",
	}
	socialDomains = []string{"facebook.com", "fb.com", "instagram.com", "t.co", "twitter.com", "x.com", "linkedin.com", "lnkd.in", "reddit.com",
		"youtube.com", "youtu.be", "tiktok.com", "threads.net", "bsky.app", "vk.com", "ok.ru", "t.me", "telegram.org", "mastodon.social",
		"news.ycombinator.com", "tumblr.com", "quora.com", "discord.com", "weibo.com", "snapchat.com", "flipboard.com"}
	socialHosts = []string{"pinterest.com", "pinterest.co.uk", "pinterest.de", "pinterest.fr", "pinterest.es", "pinterest.it", "pinterest.ca", "pinterest.com.au", "pinterest.jp", "pinterest.com.mx", "pinterest.com.br"}
)

// ReferrerCategory sorts a referrer host into search engines, social networks
// or other sites.
func ReferrerCategory(host string) string {
	switch {
	case host == "":
		return ReferrerOther
	case matchesReferrer(host, searchDomains, searchHosts):
		return ReferrerSearch
	case matchesReferrer(host, socialDomains, socialHosts):
		return ReferrerSocial
	}
	return ReferrerOther
}

func matchesReferrer(host string, domains, hosts []string) bool {
	for _, domain := range domains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return slices.Contains(hosts, host)
}

// NormalizeSearchTerm returns the term that is counted for a search query:
// Unicode NFC, lower case, single spaces. It reports false for an empty term
// and for one that may hold personal data: an "@" (e-mail addresses) or six or
// more digits in a row, also when spaces, dots, dashes, slashes, brackets or a
// plus sign separate them (phone, order and card numbers).
func NormalizeSearchTerm(query string) (string, bool) {
	term := strings.Join(strings.Fields(strings.ToLower(norm.NFC.String(query))), " ")
	if term == "" || strings.ContainsRune(term, '@') || !storage.ValidAnalyticsTerm(term) {
		return "", false
	}
	run := 0
	for _, r := range term {
		switch {
		case unicode.IsDigit(r):
			run++
			if run >= 6 {
				return "", false
			}
		case strings.ContainsRune(" .-/()+", r):
		default:
			run = 0
		}
	}
	return term, true
}
