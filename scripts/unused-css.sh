#!/bin/sh
# Lists CSS classes from web/static/css that occur neither in templates, JavaScript nor Go code.
# Only a hint, not proof: classes that are assembled by a template expression
# (e.g. "tag--{{.Kind}}") count as used if their prefix appears somewhere before "{{".
# Call from the project directory: sh scripts/unused-css.sh
set -eu

# 1. Collect all class selectors (strip comments first so that text inside them does not count)
classes=$(find web/static/css -name '*.css' -exec cat {} + \
  | perl -0pe 's{/\*.*?\*/}{}gs' \
  | grep -oE '\.[A-Za-z_][A-Za-z0-9_-]*' | sed 's/^\.//' | sort -u)

# 2. Prefixes of dynamic classes: text directly before "{{" (templates) or "${" (JS template strings)
prefixes=$( { grep -rhoE '[A-Za-z0-9_-]+\{\{' web/templates | sed 's/{{$//';
              grep -rhoE '[A-Za-z0-9_-]+\$\{' web/static/js | sed 's/\${$//'; } | sort -u)

for class in $classes; do
  # Whole-word search; "-" counts as part of the name, so that "btn" is not found in "btn--primary"
  if grep -rqE "(^|[^A-Za-z0-9_-])$class([^A-Za-z0-9_-]|$)" web/templates web/static/js --include='*.html' --include='*.js' \
     || grep -rqE "(^|[^A-Za-z0-9_-])$class([^A-Za-z0-9_-]|$)" --include='*.go' internal cmd web; then
    continue
  fi
  for prefix in $prefixes; do
    case "$class" in "$prefix"*) continue 2 ;; esac
  done
  echo "$class"
done
