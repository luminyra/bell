package rpc

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/domain/notify"
)

// loose finds email addresses and phone numbers in the words of a provider.
var loose = regexp.MustCompile(`[^\s<>"'=:;,()]+@[^\s<>"'=:;,()]+|\+[0-9]{7,15}`)

// addressesOf lists the addresses of n, the longest first, so that one that
// holds another is masked whole.
func addressesOf(n notify.Notification) []string {
	out := []string{n.Recipient.Email, n.Recipient.Phone}
	for _, c := range n.Recipient.Chats {
		out = append(out, c.ID)
	}
	for _, d := range n.Deliveries {
		if notify.ChatAt(d.Address).Group == "" {
			out = append(out, d.Address)
		}
	}
	return addressForms(out...)
}

// addressForms lists addresses in the forms in which providers repeat them,
// the longest first.
func addressForms(addresses ...string) []string {
	out := slices.Clone(addresses)
	for _, a := range out {
		// Providers repeat numbers without the plus or the calling code.
		if digits, ok := strings.CutPrefix(a, "+"); ok {
			out = append(out, digits)
			if national, ok := strings.CutPrefix(digits, "86"); ok {
				out = append(out, national)
			}
		}
	}
	out = slices.DeleteFunc(out, func(a string) bool { return a == "" })
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	return slices.Compact(out)
}

// maskText masks addresses in text, and whatever else looks like one.
func maskText(text string, addresses []string) string {
	if text == "" {
		return ""
	}
	for _, a := range addresses {
		text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(a)).ReplaceAllLiteralString(text, notify.Mask(a))
	}
	return loose.ReplaceAllStringFunc(text, func(s string) string {
		if strings.Contains(s, "***") {
			return s
		}
		return notify.Mask(s)
	})
}

// maskRecipient masks the addresses of r. A user ID and the names of groups
// tell nothing outside the platform, and stay.
func maskRecipient(r *bellv1.Recipient) {
	for _, field := range []*string{&r.Email, &r.Phone, &r.WecomUserId, &r.DingtalkUserId, &r.FeishuOpenId, &r.WechatOpenid} {
		if *field != "" {
			*field = notify.Mask(*field)
		}
	}
}
