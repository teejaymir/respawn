// Package templates embeds the HTML templates (layouts, pages, partials), the mail
// templates (mail/*.txt and mail/*.html, rendered by internal/mail) and the
// UI messages (messages/*.tmpl) into the binary. It contains no logic: package web
// parses the HTML templates, package internal/messages the messages. The German
// user interface lives only in this directory.
//
// A theme folder may contain changed copies of these files under a license of its own: see
// LICENSE-THEME-EXCEPTION.txt. Changes to the files here fall under the AGPL like the rest of Respawn.
package templates

import "embed"

// Files holds all templates and messages, paths relative to this directory
// (e.g. "pages/home.html", "messages/news.tmpl").
//
//go:embed layouts pages partials messages mail
var Files embed.FS
