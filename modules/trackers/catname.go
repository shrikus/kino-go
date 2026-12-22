package trackers

import "strings"

// CatTitle: a tracker's own section by its id, as shown to a viewer — its Russian name («Гэнг-бэнг / GangBang» —
// «Гэнг-бэнг»); "" when the tracker or the section is not known
func CatTitle(tracker, id string) string {
	f := drivers[tracker]
	if f == nil {
		return ""
	}
	for _, c := range f().Info().Cats {
		if c.ID == id {
			title, _, _ := strings.Cut(c.Desc, " / ")
			return strings.TrimSpace(title)
		}
	}
	return ""
}
