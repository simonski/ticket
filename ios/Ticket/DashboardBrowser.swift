import Combine
import UIKit
import WebKit

@MainActor
final class DashboardBrowser: NSObject, ObservableObject, WKNavigationDelegate {
    let webView = WKWebView(frame: .zero)
    private let home: URL
    private var retryURL: URL
    private var backObservation: NSKeyValueObservation?
    private var started = false

    @Published private(set) var ready = false
    @Published private(set) var loading = false
    @Published private(set) var canGoBack = false
    @Published private(set) var error: String?

    init(home: URL) {
        self.home = home
        retryURL = home
        super.init()
        webView.navigationDelegate = self
        webView.allowsBackForwardNavigationGestures = true
        backObservation = webView.observe(\.canGoBack, options: [.new]) { [weak self] _, _ in
            Task { @MainActor in
                guard let self else { return }
                self.canGoBack = self.webView.canGoBack
            }
        }
    }

    func start() {
        guard !started else { return }
        started = true
        goHome()
    }

    func goHome() { load(home) }
    func goBack() { webView.goBack() }

    func reload() {
        if error == nil && ready {
            webView.reload()
        } else {
            load(retryURL)
        }
    }

    func openInBrowser() {
        UIApplication.shared.open(webView.url ?? home)
    }

    private func load(_ address: URL) {
        error = nil
        loading = true
        retryURL = address
        webView.load(URLRequest(url: address, timeoutInterval: 15))
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
        guard let address = action.request.url else { return .cancel }
        let sameOrigin = address.scheme == "https" && address.host == home.host &&
            (address.port ?? 443) == (home.port ?? 443)
        // Open the start of the Google sign-in in the browser so it owns the whole session.
        if sameOrigin && address.path == "/auth/google" && action.navigationType == .linkActivated {
            await UIApplication.shared.open(address)
            return .cancel
        }
        guard sameOrigin else {
            if action.navigationType == .linkActivated && ["https", "http"].contains(address.scheme) {
                await UIApplication.shared.open(address)
            } else if action.targetFrame?.isMainFrame == true {
                fail("The server redirected to another address.")
            }
            return .cancel
        }
        if action.targetFrame == nil {
            webView.load(action.request)
            return .cancel
        }
        if action.targetFrame?.isMainFrame == true && action.request.httpMethod == "GET" {
            retryURL = address
        }
        return .allow
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse) async -> WKNavigationResponsePolicy {
        if response.isForMainFrame, let http = response.response as? HTTPURLResponse, http.statusCode >= 400 {
            fail("The server returned HTTP \(http.statusCode).")
            return .cancel
        }
        return .allow
    }

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        error = nil
        loading = true
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        loading = false
        ready = true
        canGoBack = webView.canGoBack
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        handle(error)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        handle(error)
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        fail("The dashboard stopped responding.")
    }

    private func handle(_ error: Error) {
        guard (error as? URLError)?.code != .cancelled else { return }
        fail(error.localizedDescription)
    }

    private func fail(_ message: String) {
        loading = false
        error = message
    }
}
