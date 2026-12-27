// Package amazon handles the [asin:XXXXXXXXXX:detail] product links.
package amazon

import (
	"net/url"
	"regexp"
)

const (
	// PartnerTag is the Amazon Associates tracking ID of this blog.
	PartnerTag = "tokuhirom-22"

	marketplace = "www.amazon.co.jp"
)

var (
	asinRe     = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	asinLinkRe = regexp.MustCompile(`\[asin:([A-Z0-9]{10}):detail]`)
)

// IsValidASIN reports whether s has the form of an ASIN.
func IsValidASIN(s string) bool {
	return asinRe.MatchString(s)
}

// ProductURL returns the product page URL with the partner tag.
// It is built only from the ASIN, so it works without calling any API.
func ProductURL(asin string) string {
	return "https://" + marketplace + "/dp/" + url.PathEscape(asin) + "?tag=" + PartnerTag
}

// ExtractASINs returns the ASINs of the product links in the markdown bodies,
// without duplicates, in order of appearance.
func ExtractASINs(bodies ...string) []string {
	seen := map[string]bool{}
	var asins []string
	for _, body := range bodies {
		for _, m := range asinLinkRe.FindAllStringSubmatch(body, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				asins = append(asins, m[1])
			}
		}
	}
	return asins
}
