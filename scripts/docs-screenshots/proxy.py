"""Cookie proxy for the docs screenshots (scripts/docs-screenshots.sh).

The headless browser starts with an empty profile and cannot log in by
itself. This proxy forwards every GET/HEAD/POST request to the app and adds the
session cookies from a curl cookie file – so the browser sees the pages
exactly like the user who logged in with curl beforehand.
Each user gets their own proxy on their own port.

POST is there for screenshots that need a filled-in HTMX form (the body and
the HTMX headers are passed on). The Origin and Sec-Fetch-Site headers of the
browser are deliberately not passed on: they name the proxy, not the app, and the
app's cross-origin protection would refuse the request. This is a docs tool for
local screenshot runs, never for production; it only forwards requests to the one
target URL given on the command line and listens on 127.0.0.1 only.

In addition, it removes `loading="lazy"` from HTML responses: the headless browser
takes the screenshot right after loading, otherwise lazily loaded images are missing.

Sections: with the request parameter `docs_section=<element-id>` the proxy
hides everything that comes before this element in the document (header, menu,
earlier cards). The section is then at the top of the image. An anchor (`#id`)
does not help: the headless screenshot always shows the top of the page, scrolling
only shifts the sticky menu bar. The parameter is not passed on to the app.

Usage: python3 proxy.py <port> <target-url> <cookie-file>
   e.g. python3 proxy.py 18091 http://127.0.0.1:18090 /tmp/…/admin.cookies

Standard library only; listens on 127.0.0.1 only.
"""

import http.client
import http.server
import re
import sys
import urllib.parse

# Name of the request parameter for sections (see module docstring).
SECTION_PARAMETER = "docs_section"

# Allowed element IDs – they end up in CSS, so only harmless characters.
SECTION_ID_PATTERN = re.compile(r"^[A-Za-z][A-Za-z0-9_-]*$")

# Headers that only apply to a single connection (hop-by-hop) or that the
# proxy sets itself – they are not passed on.
SKIPPED_RESPONSE_HEADERS = {"transfer-encoding", "connection", "content-length", "keep-alive"}

# Headers of the browser request that are passed on to the app.
FORWARDED_REQUEST_HEADERS = (
    "Accept", "Accept-Language", "User-Agent", "Content-Type",
    "HX-Request", "HX-Target", "HX-Current-URL", "HX-Trigger",
)

# Upper limit for a forwarded request body (form posts of the screenshots are tiny).
MAX_REQUEST_BODY_BYTES = 64 * 1024


def read_cookie_header(cookie_file_path):
    """Reads a curl cookie file (Netscape format) and builds the Cookie header.

    curl writes HttpOnly cookies with the prefix "#HttpOnly_" – these lines
    are not comments and must be read as well.
    """
    cookie_pairs = []
    with open(cookie_file_path, encoding="utf-8") as cookie_file:
        for line in cookie_file:
            line = line.strip()
            if line.startswith("#HttpOnly_"):
                line = line[len("#HttpOnly_"):]
            if not line or line.startswith("#"):
                continue
            fields = line.split("\t")
            if len(fields) >= 7:
                cookie_pairs.append(fields[5] + "=" + fields[6])
    return "; ".join(cookie_pairs)


def split_section_parameter(path):
    """Splits docs_section off the path: returns (path without the parameter, element ID or None)."""
    parts = urllib.parse.urlsplit(path)
    query_pairs = urllib.parse.parse_qsl(parts.query, keep_blank_values=True)
    section_ids = [value for name, value in query_pairs if name == SECTION_PARAMETER]
    remaining_query = urllib.parse.urlencode([(name, value) for name, value in query_pairs if name != SECTION_PARAMETER])
    forwarded_path = urllib.parse.urlunsplit(("", "", parts.path, remaining_query, ""))
    if section_ids and SECTION_ID_PATTERN.match(section_ids[0]):
        return forwarded_path, section_ids[0]
    return forwarded_path, None


def section_style(section_id):
    """CSS that hides everything before the element section_id.

    `:has(~ #id)` matches earlier siblings of the element, `:has(~ * #id)`
    earlier siblings of its ancestors – together everything that comes before
    it in the document. Later content stays; it lies below the section anyway.
    The ancestors become single-column: in the admin area the section would
    otherwise slip into the now empty narrow column of the side menu.
    """
    return (
        "<style>"
        "body :has(~ #%(id)s), body :has(~ * #%(id)s) { display: none !important; }"
        "body :has(#%(id)s) { grid-template-columns: minmax(0, 1fr) !important; }"
        "</style>" % {"id": section_id}
    ).encode()


def main():
    """Starts the proxy with the arguments from the command line."""
    if len(sys.argv) != 4:
        sys.exit("usage: python3 proxy.py <port> <target-url> <cookie-file>")
    listen_port = int(sys.argv[1])
    target = urllib.parse.urlsplit(sys.argv[2])
    cookie_header = read_cookie_header(sys.argv[3])

    class CookieProxyHandler(http.server.BaseHTTPRequestHandler):
        """Forwards a request with cookie to the app and returns the response."""

        def do_GET(self):
            self.forward_request()

        def do_HEAD(self):
            self.forward_request()

        def do_POST(self):
            self.forward_request()

        def forward_request(self):
            # 1. Request to the app – do not follow redirects (303 after login etc.)
            # yourself, but pass them on to the browser so that its
            # address is correct
            headers = {name: self.headers[name] for name in FORWARDED_REQUEST_HEADERS if self.headers[name]}
            if cookie_header:
                headers["Cookie"] = cookie_header
            forwarded_path, section_id = split_section_parameter(self.path)
            request_body = None
            if self.command == "POST":
                body_length = min(int(self.headers.get("Content-Length") or 0), MAX_REQUEST_BODY_BYTES)
                request_body = self.rfile.read(body_length)
            connection = http.client.HTTPConnection(target.hostname, target.port, timeout=20)
            try:
                connection.request(self.command, forwarded_path, body=request_body, headers=headers)
                response = connection.getresponse()
                body = response.read()
            except OSError as error:
                self.send_error(502, "app not reachable: %s" % error)
                return
            finally:
                connection.close()

            # 2. Adjust the HTML: switch off lazy loading, section if needed (see module docstring)
            content_type = response.getheader("Content-Type", "")
            if content_type.startswith("text/html"):
                body = body.replace(b' loading="lazy"', b"")
                if section_id:
                    body = body.replace(b"</head>", section_style(section_id) + b"</head>", 1)

            # 3. Response to the browser
            self.send_response(response.status)
            for name, value in response.getheaders():
                if name.lower() not in SKIPPED_RESPONSE_HEADERS:
                    self.send_header(name, value)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            if self.command != "HEAD":
                self.wfile.write(body)

        def log_message(self, *arguments):
            """No access log – the script output should stay readable."""

    http.server.ThreadingHTTPServer(("127.0.0.1", listen_port), CookieProxyHandler).serve_forever()


if __name__ == "__main__":
    main()
