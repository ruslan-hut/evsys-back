package websocket

import (
	"regexp"
	"unicode/utf8"
)

// The evsys log texts that carry an RFID tag (evsys master 9c58981). The
// charge-point-event subscription is on for every client by default and
// sends these texts as they are, so a user who is not an admin or an operator
// gets the tag masked (P-230). The evsys log itself stays complete for staff.
//
// Each pattern matches one whole text written by evsys, with the tag as its
// second group; a text that matches none goes out unchanged. A new evsys
// message with a tag must be added here: masking any string that looks like a
// tag would also mangle connector ids, transaction ids and statuses.
var idTagFormats = []*regexp.Regexp{
	// OCPP 1.6 Authorize, server/system_handler.go: "id tag: %s; status: %s"
	regexp.MustCompile(`^(id tag: )(.*)(; status: [^;]*)$`),
	// OCPP 1.6 RemoteStartTransaction, server/system_handler.go:
	// "remote start transaction on connector: %v; for id: %s"
	regexp.MustCompile(`^(remote start transaction on connector: [^;]*; for id: )(.*)()$`),
	// OCPP 2.0.1 Authorize, server/v201_handlers.go: "v2.0.1: idToken=%s (%s)"
	regexp.MustCompile(`^(v2\.0\.1: idToken=)(.*)( \([^()]*\))$`),
}

const (
	maskDots    = "••••"
	maskVisible = 4
)

// maskIdTag keeps the last four characters of a tag: "••••9A32". A tag of
// four characters or fewer would be shown whole that way, so it is masked
// entirely, and with the same four dots, so its length is not told either.
func maskIdTag(tag string) string {
	if tag == "" {
		return ""
	}
	n := utf8.RuneCountInString(tag)
	if n <= maskVisible {
		return maskDots
	}
	runes := []rune(tag)
	return maskDots + string(runes[n-maskVisible:])
}

// maskIdTags returns the log text with the RFID tag masked when the text is
// one of the known formats.
func maskIdTags(text string) string {
	for _, re := range idTagFormats {
		m := re.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		return m[1] + maskIdTag(m[2]) + m[3]
	}
	return text
}
