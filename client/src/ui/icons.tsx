// Icons (24×24, currentColor). Path data from Google's Material Icons, Apache License 2.0 (see THIRD-PARTY.md).
const svg = (d: string) => () => (
  <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d={d} /></svg>
)

export const IconPlay = svg('M8 5.14v13.72a1 1 0 0 0 1.5.86l11-6.86a1 1 0 0 0 0-1.72l-11-6.86A1 1 0 0 0 8 5.14z')
export const IconPause = svg('M7 5h3.5v14H7zM13.5 5H17v14h-3.5z')
export const IconBack10 = svg('M12 5V2L7 6l5 4V7a6 6 0 1 1-6 6H4a8 8 0 1 0 8-8zm-1.2 11h-1.3v-4.3l-1.3.4v-1l2.4-.9h.2zm5.6-2.3c0 .8-.2 1.4-.5 1.8-.3.4-.8.6-1.4.6-.6 0-1-.2-1.4-.6-.3-.4-.5-1-.5-1.8v-1c0-.8.2-1.4.5-1.8.3-.4.8-.6 1.4-.6.6 0 1 .2 1.4.6.3.4.5 1 .5 1.8zm-1.3-1.1c0-.5-.1-.8-.2-1-.1-.2-.3-.3-.5-.3s-.4.1-.5.3c-.1.2-.2.5-.2 1v1.3c0 .5.1.8.2 1 .1.2.3.3.5.3s.4-.1.5-.3c.1-.2.2-.6.2-1z')
export const IconFwd10 = svg('M12 5V2l5 4-5 4V7a6 6 0 1 0 6 6h2a8 8 0 1 1-8-8zm-1.2 11h-1.3v-4.3l-1.3.4v-1l2.4-.9h.2zm5.6-2.3c0 .8-.2 1.4-.5 1.8-.3.4-.8.6-1.4.6-.6 0-1-.2-1.4-.6-.3-.4-.5-1-.5-1.8v-1c0-.8.2-1.4.5-1.8.3-.4.8-.6 1.4-.6.6 0 1 .2 1.4.6.3.4.5 1 .5 1.8zm-1.3-1.1c0-.5-.1-.8-.2-1-.1-.2-.3-.3-.5-.3s-.4.1-.5.3c-.1.2-.2.5-.2 1v1.3c0 .5.1.8.2 1 .1.2.3.3.5.3s.4-.1.5-.3c.1-.2.2-.6.2-1z')
export const IconNext = svg('M6 5.5v13l9.5-6.5zM16.5 5H19v14h-2.5z')
export const IconEpisodes = svg('M19 9H2v2h17zm0-4H2v2h17zM2 15h13v-2H2zm15-2v6l5-3z') // playlist_play
// the previous: the next one mirrored
export const IconPrev = () => <span style={{ display: 'inline-flex', transform: 'scaleX(-1)' }}><IconNext /></span>
export const IconAudio = svg('M12 3v10.55A4 4 0 1 0 14 17V7h4V3z')
export const IconSubs = svg('M20 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zM4 12h4v2H4zm10 6H4v-2h10zm6 0h-4v-2h4zm0-4H10v-2h10z')
export const IconInfo = svg('M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm1 15h-2v-6h2zm0-8h-2V7h2z')
export const IconFull = svg('M4 9V4h5v2H6v3zm11-5h5v5h-2V6h-3zM6 15v3h3v2H4v-5zm12 0h2v5h-5v-2h3z')
export const IconVolume = svg('M4 9v6h4l5 4V5L8 9zm12.5 3a4.5 4.5 0 0 0-2.5-4v8a4.5 4.5 0 0 0 2.5-4zM14 3.2v2.1a7 7 0 0 1 0 13.4v2.1a9 9 0 0 0 0-17.6z')
export const IconMute = svg('M4 9v6h4l5 4V5L8 9zm16.6 3 2.1-2.1-1.4-1.4-2.1 2.1-2.1-2.1-1.4 1.4 2.1 2.1-2.1 2.1 1.4 1.4 2.1-2.1 2.1 2.1 1.4-1.4z')

// Menu icons (even-odd fill: holes stay holes whatever the path direction)
const svgEO = (d: string) => () => (
  <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path fill-rule="evenodd" d={d} /></svg>
)
export const IconArrowBack = svgEO('M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20z')
export const IconFire = svg('M19.48 12.35c-1.57-4.08-7.16-4.3-5.81-10.23.1-.44-.37-.78-.75-.55C9.29 3.71 6.68 8 8.87 13.62c.18.46-.36.89-.75.59-1.81-1.37-2-3.34-1.84-4.75.06-.52-.62-.77-.91-.34C4.69 10.16 4 11.84 4 14.37c.38 5.6 5.11 7.32 6.81 7.54 2.43.31 5.06-.14 6.95-1.87 2.08-1.93 2.84-5.01 1.72-7.69zm-9.28 5.03c1.44-.35 2.18-1.39 2.38-2.31.33-1.43-.96-2.83-.09-5.09.33 1.87 3.27 3.04 3.27 5.08.08 2.53-2.66 4.7-5.56 2.32z')
export const IconTrophy = svgEO('M19 5h-2V3H7v2H5a2 2 0 0 0-2 2v1c0 2.55 1.92 4.63 4.39 4.94A5 5 0 0 0 11 15.9V19H7v2h10v-2h-4v-3.1a5 5 0 0 0 3.61-2.96C19.08 12.63 21 10.55 21 8V7a2 2 0 0 0-2-2zM5 8V7h2v3.82C5.84 10.4 5 9.3 5 8zm14 0c0 1.3-.84 2.4-2 2.82V7h2z')
export const IconPerson = svgEO('M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zm0 2c-2.67 0-8 1.34-8 4v2h16v-2c0-2.66-5.33-4-8-4z')
export const IconCatalog = svgEO('M3 3h8v8H3zm10 0h8v8h-8zM3 13h8v8H3zm10 0h8v8h-8z')
export const IconRelease = svgEO('M19 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2zm-8 12H9.5v-2h-2v2H6V9h1.5v2.5h2V9H11zm7-1a1 1 0 0 1-1 1h-4V9h4a1 1 0 0 1 1 1zm-3.5-.5h2v-3h-2z')
export const IconTorrent = svgEO('M5 20h14v-2H5zm7-18-1.4 1.4L11 3.8V14l-3.6-3.6L6 11.8 12 18l6-6.2-1.4-1.4L13 14V3.8l.4-.4z')
export const IconMenu = svgEO('M3 6h18v2H3zm0 5h18v2H3zm0 5h18v2H3z')
export const IconSearch = svgEO('M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z')
export const IconHome = svgEO('M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z')
export const IconMovie = svgEO('M18 4l2 4h-3l-2-4h-2l2 4h-3l-2-4H8l2 4H7L5 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V4z')
export const IconLaptop = svgEO('M20 18a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2H0v2h24v-2zM4 6h16v10H4z')
export const IconTv = svgEO('M21 3H3a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h5v2h8v-2h5a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2zm0 14H3V5h18z')
// devices: a phone, a tablet
export const IconPhone = svgEO('M17 1H7a2 2 0 0 0-2 2v18a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V3a2 2 0 0 0-2-2zm0 18H7V5h10z')
export const IconTablet = svgEO('M19 1H5a2 2 0 0 0-2 2v18a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V3a2 2 0 0 0-2-2zm0 18H5V4h14z')
// live TV: a set with an aerial
export const IconRadio = svg('M3.24 6.15C2.51 6.43 2 7.17 2 8v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V8c0-1.11-.89-2-2-2H8.3l8.26-3.34L15.88 1zM7 20a3 3 0 1 1 0-6 3 3 0 0 1 0 6zm13-8h-2v-2h-2v2H4V8h16z')
export const IconLive = svgEO('M21 6h-7.59l3.29-3.29L16 2l-4 4-4-4-.71.71L10.59 6H3a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h18a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2zm0 14H3V8h18z')
export const IconCartoon = svgEO('M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zM8.5 8a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3zm7 0a1.5 1.5 0 1 1 0 3 1.5 1.5 0 0 1 0-3zM12 17.5A5.5 5.5 0 0 1 6.9 14h10.2a5.5 5.5 0 0 1-5.1 3.5z')
export const IconAdult = svgEO('M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54z')
export const IconAnime = svgEO('M12 17.27 18.18 21l-1.64-7.03L22 9.24l-7.19-.61L12 2 9.19 8.63 2 9.24l5.46 4.73L5.82 21z')
export const IconBookmark = svgEO('M17 3H7a2 2 0 0 0-2 2v16l7-3 7 3V5a2 2 0 0 0-2-2z')
// the same, empty: a title not in the bookmarks (the card's button)
export const IconBookmarkEmpty = svgEO('M17 3H7a2 2 0 0 0-2 2v16l7-3 7 3V5a2 2 0 0 0-2-2zm0 15-5-2.18L7 18V5h10z')
export const IconHelp = svgEO('M20 2H4a2 2 0 0 0-2 2v18l4-4h14a2 2 0 0 0 2-2V4a2 2 0 0 0-2-2zm0 14H5.2L4 17.2V4h16v12zM7 9h2v2H7zm4 0h2v2h-2zm4 0h2v2h-2z') // a message
export const IconPlans = svgEO('M20 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zm0 14H4v-6h16v6zm0-10H4V6h16v2z') // a bank card
export const IconHistory = svgEO('M13 3a9 9 0 0 0-9 9H1l3.9 3.9L9 12H6a7 7 0 1 1 2.06 4.94l-1.42 1.42A9 9 0 1 0 13 3zm-1 5v5.4l4.3 2.6.8-1.3-3.6-2.1V8z')
export const IconPulse = svgEO('M3 13h4.3l2.2-5.6 4.1 12.3L17 13h4v-2h-5.3l-1.9 4.1L9.6 2.6 6 11H3z')
export const IconSettings = svgEO('M19.14 12.94a7.6 7.6 0 0 0 0-1.88l2.03-1.58a.49.49 0 0 0 .12-.61l-1.92-3.32a.49.49 0 0 0-.59-.22l-2.39.96a7 7 0 0 0-1.62-.94l-.36-2.54a.48.48 0 0 0-.48-.41h-3.84a.47.47 0 0 0-.47.41l-.36 2.54a7.4 7.4 0 0 0-1.62.94l-2.39-.96a.48.48 0 0 0-.59.22L2.74 8.87a.47.47 0 0 0 .12.61l2.03 1.58a7.5 7.5 0 0 0 0 1.88l-2.03 1.58a.49.49 0 0 0-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54a7 7 0 0 0 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32a.48.48 0 0 0-.12-.61zM12 15.6a3.6 3.6 0 1 1 0-7.2 3.6 3.6 0 0 1 0 7.2z')
