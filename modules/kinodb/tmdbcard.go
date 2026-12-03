package kinodb

// tmdbIndex: the titles with TMDB's card, counted without reading them all
const tmdbIndex = `CREATE INDEX IF NOT EXISTS title_src_tmdb ON title_src(title) WHERE src = 'tmdb'`

// titlesByVotes: the live titles, the most voted first (the TMDB walk's order, and its goal counted)
const titlesByVotes = `CREATE INDEX IF NOT EXISTS titles_by_votes ON titles(votes DESC, id) WHERE merged_into = 0 AND deleted = 0`
