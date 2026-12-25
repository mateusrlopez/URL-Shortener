package config

// Links is what creating a link needs.
type Links struct {
	// ShortURL is the public address of the links, such as
	// http://s.localhost:8080, without a trailing slash.
	ShortURL string
	// BlocklistFile is the file of blocked domains, which the links module
	// reads at startup.
	BlocklistFile string
}

func loadLinks(lookup func(string) (string, bool), invalid func(name, rule string)) Links {
	links := Links{ShortURL: "http://s.localhost:8080"}
	if v, set := lookup("SHORT_URL"); set {
		links.ShortURL = v
	}
	// The same rules as APP_URL.
	if shortURL, ok := parseAppURL(links.ShortURL); ok {
		links.ShortURL = shortURL
	} else {
		invalid("SHORT_URL", "must be an http or https URL with a host name and no path, such as http://s.localhost:8080")
	}
	links.BlocklistFile, _ = lookup("BLOCKLIST_FILE")
	if links.BlocklistFile == "" {
		invalid("BLOCKLIST_FILE", "is required and must name the file of blocked domains")
	}
	return links
}
