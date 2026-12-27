import SwiftUI

/// The screen of a route.
struct ScreenView: View {
    var route: Route

    var body: some View {
        switch route {
        case .home: HomeView(cat: "")
        case .section(let c): HomeView(cat: c)
        case .card(let i): CardView(item: i)
        case .watch(let q): ReleasesView(query: q)
        case .genre(let k, let id, _): HomeView(cat: k, genre: id)
        case .releases: ListingView(listing: .releases)
        case .list(let l): ListingView(listing: l)
        case .bookmarks: LibraryView(past: false)
        case .history: LibraryView(past: true)
        case .persons: PersonsView()
        case .person(let r, let p): PersonView(ref: r, photo: p)
        case .catalog: CatalogView()
        case .search: SearchView()
        case .find(let q): SearchView(text: q)
        case .live: ChannelsView()
        case .radio: RadioView()
        case .settings: SettingsView()
        case .page(let p): SettingsPageView(page: p)
        case .torrents: TorrentsView()
        case .status: StatusView()
        }
    }
}
