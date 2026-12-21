import SwiftUI
import WebKit

@main
struct TicketApp: App {
    private var dashboardURL: URL? {
        guard let host = Bundle.main.object(forInfoDictionaryKey: "TicketDashboardHost") as? String,
              !host.isEmpty else { return nil }
        var address = URLComponents()
        address.scheme = "https"
        address.host = host
        address.path = "/"
        return address.url
    }

    var body: some Scene {
        WindowGroup {
            if let dashboardURL {
                TicketDashboard(url: dashboardURL)
            } else {
                ContentUnavailableView("Ticket server unavailable", systemImage: "network.slash")
            }
        }
    }
}

private struct TicketDashboard: View {
    @StateObject private var browser: DashboardBrowser

    init(url: URL) {
        _browser = StateObject(wrappedValue: DashboardBrowser(home: url))
    }

    var body: some View {
        NavigationStack {
            ZStack(alignment: .top) {
                WebSurface(webView: browser.webView)
                    .accessibilityHidden(!browser.ready || browser.error != nil)
                if let error = browser.error {
                    ContentUnavailableView {
                        Label("Couldn’t open Ticket", systemImage: "wifi.slash")
                    } description: {
                        Text(error)
                    } actions: {
                        Button("Try Again", action: browser.reload)
                            .buttonStyle(.borderedProminent)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(.background)
                } else if !browser.ready {
                    ProgressView("Loading Ticket…")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(.background)
                } else if browser.loading {
                    ProgressView().progressViewStyle(.linear)
                }
            }
            .navigationTitle("Ticket")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button(action: browser.goBack) {
                        Label("Back", systemImage: "chevron.left")
                    }
                    .disabled(!browser.canGoBack)
                }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button(action: browser.goHome) {
                        Label("Projects", systemImage: "rectangle.grid.1x2")
                    }
                    Menu {
                        Button("Reload", systemImage: "arrow.clockwise", action: browser.reload)
                        Button("Open in Browser", systemImage: "safari", action: browser.openInBrowser)
                    } label: {
                        Label("Page options", systemImage: "ellipsis.circle")
                    }
                }
            }
            .task { browser.start() }
        }
    }
}

private struct WebSurface: UIViewRepresentable {
    let webView: WKWebView

    func makeUIView(context: Context) -> WKWebView { webView }
    func updateUIView(_ view: WKWebView, context: Context) {}
}
