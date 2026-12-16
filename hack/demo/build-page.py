#!/usr/bin/env python3
"""Builds docs/demo/index.html from page.html.

Inlines the stylesheet of the pinned asciinema-player 3.8.0 (the script is
loaded from jsDelivr):

    build-page.py page.html asciinema-player.css <out dir>
"""

import os
import sys

page_file, css_file, out = sys.argv[1:4]
page = open(page_file).read().replace("{{PLAYER_CSS}}", open(css_file).read().strip())
with open(os.path.join(out, "index.html"), "w") as f:
    f.write(
        '<!doctype html>\n<html lang="en">\n<head>\n<meta charset="utf-8">\n'
        '<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">\n'
        "<title>SCarpenter walkthrough</title>\n</head>\n<body>\n" + page + "\n</body>\n</html>\n"
    )
print(f"wrote {out}/index.html")
