package adult

import "testing"

func TestFits(t *testing.T) {
	gift := []string{"Chloe Vale", "First BGG"}
	for _, c := range []struct {
		title     string
		who       []string
		release   string
		ok, exact bool
	}{
		// what PornoLab gives for the scene's title
		{"One Big Gift For Two", gift, "Anal Overdose / Анальная Передозировка (EvilAngel) [2010 г., Anal, Big Ass, 1080p, WEB-DL] (Charlotte Vale)", false, false},
		{"One Big Gift For Two", gift, "Chloe Vale - Lesly Nilson (12 роликов) Pack [2024, Big Ass, Big Tits, Throat, Facial, Teen, 1080p]", false, false},
		{"One Big Gift For Two", gift, "[PinkoClub.com] Stassy Sinclair - Gift For Two [2020 г., Gonzo, Hardcore, All Sex, 720p]", false, false},
		{"One Big Gift For Two", gift, "[FirstBGG.com] Chloe Vale - One Big Gift for Two [2026, FFM, 1080p]", true, true},
		{"Amy's Anal Training", []string{"Amy Quinn"}, "[SisLovesMe.com] Amy Quinn - Amy’s Anal Training [2023-03-17, 1080p]", true, true},
		{"Black Lace", []string{"Somebody", "Sis Loves Me"}, "[SisLovesMe.com] Jenny ( 2v Black lace / 15.01.16) [2016 г., Solo]", true, true},
		// nobody known is named
		{"It Just Looks Abused", []string{"Rissa 194"}, "[X.com] Rissa May - It Just Looks Abused [2160p]", true, false},
		{"Sweet Lolitas", nil, "Sweet Lolitas (MMV) [2018 г., 720p]", true, false},
		{"Black Lace", nil, "Red and Black Lace (MMV) [2018 г., 720p]", false, false},
		// the parts of a series
		{"Stacked 2", []string{"Hard X"}, "Stacked 2 / В Ячейке 2 (Mason, Hard X) [2014 г., Gonzo, Big Tits, Anal, 720p]", true, true},
		{"Stacked 2", []string{"Hard X"}, "Stacked / В Ячейке (Mason, Hard X) [2012 г., 720p]", false, false},
		{"Stacked", []string{"Hard X"}, "Stacked 2 / В Ячейке 2 (Mason, Hard X) [2014 г., 720p]", false, false},
		{"Juicy Licks Vol. 03", []string{"Reality Kings"}, "Juicy Licks 3 (Reality Kings)", true, true},
		// the genres are no title
		{"Big Tits, Anal", []string{"Sexy Susi"}, "Best of Sexy Susi [2015 г., MILF, Anal, Big Tits, Blowjobs]", false, false},
		{"JUR-959", nil, "[JUR-959] Name [cen] [2026 г., 1080p]", true, true},
		{"JUR-959", nil, "[JUR-9591] Name", false, false},
		{"JUR-059", nil, "jur00059 Name", true, true},
		{"", nil, "Anything", false, false},
	} {
		if ok, exact := NewFitter(c.title, c.who).Fits(c.release); ok != c.ok || exact != c.exact {
			t.Errorf("%q in %q: %v, %v", c.title, c.release, ok, exact)
		}
	}
}
