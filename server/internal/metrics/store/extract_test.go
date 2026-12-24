package store

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// AC-EVT-02: the referrer domain is the host in lowercase, without port or
// leading "www.", and only http and https have one.
func TestReferrerDomain(t *testing.T) {
	for referrer, want := range map[string]string{
		"https://example.com":                         "example.com",
		"http://example.com/path?q=1#f":               "example.com",
		"HTTPS://WWW.Example.COM/Path":                "example.com",
		"https://example.com:8443/":                   "example.com",
		"https://user:secret@www.example.com:443/x":   "example.com",
		"https://news.example.com/":                   "news.example.com",
		"https://m.www.example.com/":                  "m.www.example.com",
		"https://www.www.example.com/":                "www.example.com",
		"https://wwwexample.com/":                     "wwwexample.com",
		"https://www/":                                "www",
		"https://www./":                               "",
		"https://BÜCHER.de/":                          "bücher.de",
		"https://b%C3%BCcher.de/":                     "bücher.de",
		"https://www.xn--bcher-kva.de/":               "xn--bcher-kva.de",
		"http://192.0.2.7:80/":                        "192.0.2.7",
		"http://[2001:DB8::1]:8080/":                  "2001:db8::1",
		"http://[2001:db8::1]/":                       "2001:db8::1",
		"android-app://com.example.app/":              "",
		"ftp://example.com/":                          "",
		"file:///etc/hosts":                           "",
		"mailto:someone@example.com":                  "",
		"https:example.com":                           "",
		"//example.com/":                              "",
		"example.com":                                 "",
		"www.example.com/page":                        "",
		"https://":                                    "",
		"https://:8080/":                              "",
		"http://[2001:db8::1":                         "",
		"https://exa mple.com/":                       "",
		"https://example.com:port/":                   "",
		"https://%ff.example.com/":                    "",
		"https://%C2%A0.example.com/":                 "",
		"https://a\uFFFDb.com/":                       "",
		" https://example.com/":                       "",
		"::::":                                        "",
		"not a referrer":                              "",
		"":                                            "",
		"https://" + strings.Repeat("a", 3000) + "/x": strings.Repeat("a", 3000),
	} {
		if got := referrerDomain(referrer); got != want {
			t.Errorf("referrerDomain(%.60q) = %.60q, want %.60q", referrer, got, want)
		}
	}
}

const (
	chromeWindows = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"
	safariIPhone  = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Mobile/15E148 Safari/604.1"
)

// AC-EVT-02: browser, operating system and device, by name and without
// version. What is unknown is no value, and a bot has no device.
func TestParseAgent(t *testing.T) {
	for _, test := range []struct {
		name, header string
		want         agent
	}{
		{"Chrome on Windows", chromeWindows, agent{"Chrome", "Windows", "Desktop"}},
		{"Edge", chromeWindows + " Edg/141.0.0.0", agent{"Edge", "Windows", "Desktop"}},
		{"Opera", chromeWindows + " OPR/122.0.0.0", agent{"Opera", "Windows", "Desktop"}},
		{
			"Firefox on Linux", "Mozilla/5.0 (X11; Linux x86_64; rv:144.0) Gecko/20100101 Firefox/144.0",
			agent{"Firefox", "Linux", "Desktop"},
		},
		{
			"Safari on macOS",
			"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Safari/605.1.15",
			agent{"Safari", "MacOS", "Desktop"},
		},
		{"Safari on iPhone", safariIPhone, agent{"Safari", "iOS", "Mobile"}},
		{
			"Safari on iPad",
			"Mozilla/5.0 (iPad; CPU OS 18_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.6 Mobile/15E148 Safari/604.1",
			agent{"Safari", "iOS", "Tablet"},
		},
		{
			"Chrome on Android",
			"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36",
			agent{"Chrome", "Android", "Mobile"},
		},
		{
			"Samsung Browser",
			"Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/28.0 Chrome/130.0.0.0 Mobile Safari/537.36",
			agent{"Samsung Browser", "Android", "Mobile"},
		},
		{"Googlebot", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", agent{}},
		{"curl", "curl/8.16.0", agent{}},
		{"preview of a chat", "facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)", agent{}},
		{"empty", "", agent{}},
		{"unknown", "something of its own", agent{}},
	} {
		if got := parseAgent(test.header); got != test.want {
			t.Errorf("%s: %+v, want %+v", test.name, got, test.want)
		}
	}
}

// A bot that says it is a browser keeps what it says, without a device.
func TestParseAgentBotHasNoDevice(t *testing.T) {
	got := parseAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/141.0.0.0 Safari/537.36")
	if got.device != "" || got.os != "Windows" {
		t.Errorf("%+v, want Windows and no device", got)
	}
}

func FuzzExtract(f *testing.F) {
	f.Add("https://www.example.com:1/", chromeWindows)
	f.Add("http://%ff\x00/", safariIPhone)
	f.Fuzz(func(t *testing.T, referrer, header string) {
		referrer, header = clean(referrer), clean(header)
		a := parseAgent(header)
		for _, value := range []string{referrer, header, referrerDomain(referrer), a.browser, a.os, a.device} {
			if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
				t.Errorf("PostgreSQL refuses %q", value)
			}
		}
	})
}
