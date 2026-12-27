package torrserver

import "testing"

func TestPickFile(t *testing.T) {
	movie := describe([]tsFile{
		{0, "Dune.Part.Two.2024/Sample/sample.mkv", 50 << 20},
		{1, "Dune.Part.Two.2024/Dune.Part.Two.2024.2160p.mkv", 70 << 30},
		{2, "Dune.Part.Two.2024/Subs/rus.srt", 1 << 10},
	})
	if f := pickFile(movie, 0, 0); f == nil || f.ID != 1 {
		t.Fatalf("movie: %+v", f)
	}

	pack := describe([]tsFile{
		{0, "The.Sopranos.S02/The.Sopranos.S02E01.1080p.mkv", 3 << 30},
		{1, "The.Sopranos.S02/The.Sopranos.S02E02.1080p.mkv", 3 << 30},
		{2, "The.Sopranos.S02/The.Sopranos.S02E03.1080p.mkv", 3 << 30},
	})
	if f := pickFile(pack, 2, 3); f == nil || f.ID != 2 {
		t.Fatalf("S02E03: %+v", f)
	}

	ru := describe([]tsFile{
		{5, "Клан Сопрано/Сезон 2/01. Пилот.mkv", 1 << 30},
		{6, "Клан Сопрано/Сезон 2/02. Вторая.mkv", 1 << 30},
		{7, "Клан Сопрано/Сезон 3/01. Третий.mkv", 1 << 30},
	})
	if f := pickFile(ru, 3, 1); f == nil || f.ID != 7 {
		t.Fatalf("season from the folder: %+v", f)
	}

	plain := describe([]tsFile{{1, "Show/b.mkv", 1 << 30}, {0, "Show/a.mkv", 1 << 30}, {2, "Show/c.mkv", 1 << 30}})
	if f := pickFile(plain, 1, 2); f == nil || f.Path != "Show/b.mkv" {
		t.Fatalf("unnumbered files in name order: %+v", f)
	}
	// «Смотреть» on a season, no episode asked: its first episode, not the biggest file
	big := describe([]tsFile{
		{0, "Show.S02/Show.S02E01.mkv", 2 << 30},
		{1, "Show.S02/Show.S02E02.mkv", 2 << 30},
		{2, "Show.S02/Show.S02E03.mkv", 4 << 30},
	})
	if f := pickFile(big, 2, 0); f == nil || f.ID != 0 {
		t.Fatalf("season start: the first episode, got %+v", f)
	}
	if f := pickFile(plain, 1, 0); f == nil || f.Path != "Show/a.mkv" {
		t.Fatalf("season start, unnumbered: the first by name, got %+v", f)
	}
	if f := pickFile(pack, 2, 9); f != nil {
		t.Fatalf("a missing episode must not pick another one: %+v", f)
	}
	if f := describe([]tsFile{{0, "x/1x05 Название.mkv", 1}})[0]; f.Season != 1 || f.Episode != 5 {
		t.Fatalf("1x05: %+v", f)
	}
}

func TestSeveralVideos(t *testing.T) {
	film := describe([]tsFile{
		{0, "Film/Sample/sample.mkv", 50 << 20}, {1, "Film/Film.2160p.mkv", 40 << 30}, {2, "Film/Extras/Making.of.mkv", 2 << 30},
	})
	if severalVideos(film) {
		t.Fatal("a film beside its sample and extras")
	}
	season := describe([]tsFile{{0, "Show/Episode one.mkv", 3 << 30}, {1, "Show/Episode two.mkv", 3 << 30}})
	if !severalVideos(season) {
		t.Fatal("a season without numbers")
	}
	disc := describe([]tsFile{{0, "Film/BDMV/STREAM/00001.m2ts", 30 << 30}, {1, "Film/BDMV/STREAM/00002.m2ts", 20 << 30}})
	if severalVideos(disc) {
		t.Fatal("a disc is one film")
	}
}

// a Blu-ray's image (a 3D disc in one .iso) is the release's video: picked, not «no fitting video file»
func TestDiscImage(t *testing.T) {
	files := describe([]tsFile{{0, "A_CHRISTMAS_CAROL_2009_3D_EUR.iso", 50 << 30}})
	if !files[0].Video {
		t.Fatal(".iso is a video")
	}
	if f := pickFile(files, 0, 0); f == nil || f.ID != 0 {
		t.Fatalf("the image picked: %+v", f)
	}
}

func TestDescribeAnime(t *testing.T) {
	d := "Ore dake Level Up na Ken/Season 1/"
	files := describe([]tsFile{
		{1, d + "[Xspitfire911] Ore dake Level Up na Ken 01 [BDRip 1080p x265 FLAC].mkv", 1 << 30},
		{2, d + "[Xspitfire911] Ore dake Level Up na Ken 02v2 [BDRip 1080p x265 FLAC].mkv", 1 << 30},
		{3, "[Group] Show - 11.mkv", 1 << 30},
		{4, "[Group] Show - 12.mkv", 1 << 30},
		{5, "Films/District 09 (2009).mkv", 1 << 30},
		{6, "Films/Se7en 1995.mkv", 1 << 30},
		{7, "Show/Ep 07.mkv", 1 << 30},
		{8, "Show/Show.E08.1080p.mkv", 1 << 30},
		{9, "Show/[S01E09] Pilot.mkv", 1 << 30},
		{10, "Show/[Group] 10 Name.mkv", 1 << 30},
	})
	for i, want := range []int{1, 2, 11, 12, 0, 0, 7, 8, 9, 10} {
		if files[i].Episode != want {
			t.Errorf("%s: episode %d, want %d", files[i].Path, files[i].Episode, want)
		}
	}
	if p := pickFile(files[:2], 1, 2); p == nil || p.ID != 2 {
		t.Errorf("S1E2: %+v", p)
	}
}
