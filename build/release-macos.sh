#!/usr/bin/env bash
# Builds the macOS packages locally, signs them with Developer ID, notarizes
# and staples them, and adds them to the draft release that the release
# workflow created for the tag (Windows and Linux packages come from CI).
#
# Usage: build/release-macos.sh 0.2.1      (after pushing the tag v0.2.1 and
#                                           waiting for the workflow)
#
# One-time setup:
#   - "Developer ID Application" certificate of the team in the keychain
#   - notary credentials in the keychain (shared by the team's apps):
#       xcrun notarytool store-credentials presently-notary \
#         --apple-id <id> --team-id 7XW8432Z53
#   - wails3 (same version as the workflow), Go, Node and gh installed, gh logged in
set -euo pipefail

VERSION=${1:?usage: build/release-macos.sh <version>, e.g. 0.2.1}
TEAM_ID=7XW8432Z53
NOTARY_PROFILE=${NOTARY_PROFILE:-presently-notary}
TAG="v$VERSION"
APP_NAME=PersonalRAG
OUT=dist-macos
ZIP="$APP_NAME-$VERSION-macos-universal.zip"
DMG="$APP_NAME-$VERSION-macos-universal.dmg"

cd "$(dirname "$0")/.."

die() { echo "error: $*" >&2; exit 1; }
step() { echo "==> $*"; }

step "Checking preconditions"
[[ $VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || die "version must look like 1.2.3"
[[ -z $(git status --porcelain --untracked-files=no) ]] || die "working tree not clean"
[[ $(git rev-parse HEAD) == "$(git rev-parse "$TAG^{commit}" 2>/dev/null)" ]] \
    || die "HEAD is not the commit of tag $TAG (git checkout $TAG)"
IDENTITY=$(security find-identity -v -p codesigning \
    | sed -n "s/.*\"\(Developer ID Application: .*($TEAM_ID)\)\".*/\1/p" | head -n 1)
[[ -n $IDENTITY ]] || die "no \"Developer ID Application\" certificate for team $TEAM_ID in the keychain"
xcrun notarytool history --keychain-profile "$NOTARY_PROFILE" >/dev/null 2>&1 \
    || die "notary profile \"$NOTARY_PROFILE\" missing (xcrun notarytool store-credentials)"
gh auth status >/dev/null 2>&1 || die "gh is not logged in (gh auth login)"
[[ $(gh release view "$TAG" --json isDraft --jq .isDraft 2>/dev/null) == true ]] \
    || die "no draft release $TAG (did the release workflow finish?)"

# The version lands in tracked files, exactly as in the workflow; undo it afterwards.
trap 'git checkout --quiet -- .' EXIT
build/set-version.sh "$VERSION"

step "Building the universal app"
(cd frontend && npm ci)
wails3 generate bindings -ts
(cd frontend && npm run build)
wails3 task darwin:package:universal
APP="bin/$APP_NAME.app"

step "Signing the app"
xattr -cr "$APP"
codesign --force --options runtime --timestamp --sign "$IDENTITY" "$APP"
codesign --verify --strict --deep "$APP"

# Submits a file to Apple and waits; prints Apple's log when it is not accepted.
notarize() {
    local json="$OUT/notary.json"
    xcrun notarytool submit "$1" --keychain-profile "$NOTARY_PROFILE" --wait \
        --output-format json > "$json"
    if [[ $(plutil -extract status raw "$json") != Accepted ]]; then
        xcrun notarytool log "$(plutil -extract id raw "$json")" --keychain-profile "$NOTARY_PROFILE" || true
        die "notarization of $1 failed"
    fi
}

rm -rf "$OUT"
mkdir -p "$OUT"

step "Notarizing the app (takes a few minutes)"
ditto -c -k --keepParent "$APP" "$OUT/notarize.zip"
notarize "$OUT/notarize.zip"
xcrun stapler staple -q "$APP"
spctl --assess --type execute "$APP" || die "Gatekeeper rejects the app"
ditto -c -k --keepParent "$APP" "$OUT/$ZIP"

step "Building, signing and notarizing the disk image"
wails3 task darwin:create:dmg
src=$(find bin -maxdepth 2 -name '*.dmg' | head -n 1)
[[ -n $src ]] || die "no .dmg in bin"
cp "$src" "$OUT/$DMG"
codesign --force --timestamp --sign "$IDENTITY" "$OUT/$DMG"
notarize "$OUT/$DMG"
xcrun stapler staple -q "$OUT/$DMG"
spctl --assess --type open --context context:primary-signature "$OUT/$DMG" \
    || die "Gatekeeper rejects the disk image"

step "Adding the packages to draft release $TAG"
gh release download "$TAG" --pattern SHA256SUMS.txt --dir "$OUT" --clobber \
    || die "SHA256SUMS.txt missing in the draft release"
# Replace earlier macOS lines (a rerun), then add the signed packages.
grep -v -- "-macos-" "$OUT/SHA256SUMS.txt" > "$OUT/SHA256SUMS.new" || true
(cd "$OUT" && shasum -a 256 "$ZIP" "$DMG") >> "$OUT/SHA256SUMS.new"
mv "$OUT/SHA256SUMS.new" "$OUT/SHA256SUMS.txt"
gh release upload "$TAG" "$OUT/$ZIP" "$OUT/$DMG" "$OUT/SHA256SUMS.txt" --clobber
echo "Done. Check the draft and publish it on GitHub."
