#!/usr/bin/env bash
# Checks the relative links and images in README.md, CLAUDE.md, SECURITY.md, the rules and agents for Claude Code
# (.claude/rules, .claude/agents) and the wiki (docs/**/*.md): every target must exist as a file or folder.
#
# - Checked are Markdown links [text](target) and images ![alt](target).
# - Skipped are http(s):// and mailto: links, pure anchors (#section)
#   and everything in code blocks (```) and inline code (`…`) – these hold
#   examples, not real links.
# - The anchors (#section, target.md#section) are checked afterwards by
#   scripts/check-docs-anchors (Go), which forms them like Gitea's renderer.
#
# Output per broken link or anchor: file:line: target. Exit code 1 if there are any.
# Call from the project directory or from anywhere: bash scripts/check-docs-links.sh
set -euo pipefail

project_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$project_dir"

broken_link_count=0

# checkFile checks all links of one Markdown file.
checkFile() {
	local markdown_file="$1"
	local file_dir line_number=0 is_in_code_block=false line target path
	file_dir="$(dirname "$markdown_file")"

	while IFS= read -r line || [[ -n "$line" ]]; do
		line_number=$((line_number + 1))

		# 1. Skip code blocks (lines starting with ``` or ~~~ toggle the state)
		if [[ "$line" =~ ^[[:space:]]*(\`\`\`|~~~) ]]; then
			if $is_in_code_block; then is_in_code_block=false; else is_in_code_block=true; fi
			continue
		fi
		$is_in_code_block && continue
		[[ "$line" == *"]("* ]] || continue   # fast path: skip lines without a link

		# 2. Remove inline code so that `[a](b)` in backticks does not count
		line="$(sed -E 's/`[^`]*`//g' <<<"$line")"

		# 3. Extract all targets of the form ](target) or ](target "title")
		while IFS= read -r target; do
			[[ -z "$target" ]] && continue
			target="${target%% *}"       # cut off the optional title
			target="${target#<}"         # Markdown also allows <target>
			target="${target%>}"
			case "$target" in
				http://* | https://* | mailto:* | \#*) continue ;;
			esac
			path="${target%%#*}"         # ignore the anchor
			path="${path%%\?*}"
			[[ -z "$path" ]] && continue
			if [[ ! -e "$file_dir/$path" ]]; then
				echo "$markdown_file:$line_number: $target"
				broken_link_count=$((broken_link_count + 1))
			fi
		done < <(grep -oE '\]\([^)]+\)' <<<"$line" | sed -E 's/^\]\(//; s/\)$//')
	done <"$markdown_file"
}

while IFS= read -r markdown_file; do
	checkFile "$markdown_file"
done < <({ printf '%s\n' README.md CLAUDE.md SECURITY.md; find .claude/rules .claude/agents docs -name '*.md' | sort; })

if ((broken_link_count > 0)); then
	echo "$broken_link_count broken link(s)" >&2
	exit 1
fi
echo "all links ok"

# Anchors: only once every linked file exists
go run ./scripts/check-docs-anchors
