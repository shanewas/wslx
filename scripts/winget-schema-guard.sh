#!/usr/bin/env bash
# winget-schema-guard.sh <manifest-dir>
#
# GoReleaser's winget pipe hardcodes the manifest schema it renders
# (ManifestVersion 1.10.0 today) and offers no way to configure it, while
# winget-pkgs deprecates old schemas over time -- the v0.1.2 submission
# stalled 12 days on one. This guard runs on the rendered manifests before
# anything is published: it rewrites ManifestVersion and the $schema
# references to the pinned schema below, and fails the release on any
# manifest it does not recognise instead of letting a bad one reach the
# winget-pkgs pull request.
#
# When winget-pkgs moves on, bump TARGET_SCHEMA to the schema used by a
# recently merged manifest under manifests/s/ in microsoft/winget-pkgs,
# and add the new GoReleaser-rendered value to KNOWN_SCHEMAS if it changed.
set -euo pipefail

TARGET_SCHEMA="1.28.0"
# Schema values this guard knows how to bump: what GoReleaser renders now,
# and the target itself so re-running the guard stays green.
KNOWN_SCHEMAS="1.10.0 $TARGET_SCHEMA"
PACKAGE_IDENTIFIER="Shanewas.wslx"

fail() { echo "winget-schema-guard: $*" >&2; exit 1; }

known() {
  case " $KNOWN_SCHEMAS " in
    *" $1 "*) return 0 ;;
    *) return 1 ;;
  esac
}

manifest_version() {
  sed -n 's/^ManifestVersion: //p' "$1"
}

schema_version() {
  grep -o 'winget-manifest\.[a-zA-Z]*\.[0-9][0-9.]*\.schema\.json' "$1" \
    | sed -E 's/.*\.([0-9]+\.[0-9]+\.[0-9]+)\.schema\.json/\1/'
}

[ $# -eq 1 ] || fail "usage: $0 <manifest-dir>"
dir=$1
[ -d "$dir" ] || fail "no such directory: $dir"

files=(
  "$dir/$PACKAGE_IDENTIFIER.yaml"
  "$dir/$PACKAGE_IDENTIFIER.installer.yaml"
  "$dir/$PACKAGE_IDENTIFIER.locale.en-US.yaml"
)

for f in "${files[@]}"; do
  [ -s "$f" ] || fail "manifest missing or empty: $f"
done
for extra in "$dir"/*.yaml; do
  case " ${files[*]} " in
    *" $extra "*) ;;
    *) fail "unexpected manifest in $dir: $extra" ;;
  esac
done

for f in "${files[@]}"; do
  [ "$(grep -c '^ManifestVersion: ' "$f" || true)" -eq 1 ] \
    || fail "$f: expected exactly one ManifestVersion line"
  [ "$(grep -o 'winget-manifest\.[a-zA-Z]*\.[0-9][0-9.]*\.schema\.json' "$f" | wc -l)" -eq 1 ] \
    || fail "$f: expected exactly one \$schema reference"
  grep -q "^PackageIdentifier: $PACKAGE_IDENTIFIER\$" "$f" \
    || fail "$f: PackageIdentifier is not $PACKAGE_IDENTIFIER"

  mv=$(manifest_version "$f")
  sv=$(schema_version "$f")
  [ "$mv" = "$sv" ] \
    || fail "$f: ManifestVersion $mv does not match \$schema version $sv"
  known "$mv" \
    || fail "$f: unknown schema $mv (known: $KNOWN_SCHEMAS); refusing to guess a bump"

  if [ "$mv" != "$TARGET_SCHEMA" ]; then
    sed -i -E \
      -e "s/^ManifestVersion: .*/ManifestVersion: $TARGET_SCHEMA/" \
      -e "s|(winget-manifest\.[a-zA-Z]+\.)[0-9]+\.[0-9]+\.[0-9]+(\.schema\.json)|\1$TARGET_SCHEMA\2|" \
      "$f"
    echo "winget-schema-guard: $f: $mv -> $TARGET_SCHEMA"
  else
    echo "winget-schema-guard: $f: already $TARGET_SCHEMA"
  fi

  [ "$(manifest_version "$f")" = "$TARGET_SCHEMA" ] \
    && [ "$(schema_version "$f")" = "$TARGET_SCHEMA" ] \
    || fail "$f: rewrite to $TARGET_SCHEMA did not take"
done

echo "winget-schema-guard: all manifests at schema $TARGET_SCHEMA"
