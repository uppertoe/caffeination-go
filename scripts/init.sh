#!/usr/bin/env bash
# init.sh — turn a fresh copy of vps-app-template into your app.
#
# Run it once, from the repository root, straight after "Use this template":
#
#   scripts/init.sh
#
# It asks for the app's name, title, address and data class, renames
# everything in one pass, removes the files that belong only to the
# template, regenerates the Caddy snippet and connections page, and runs the
# tests. It writes no secrets and changes nothing outside this folder.
#
# For CI and scripted use, every answer can be given as a flag:
#   scripts/init.sh --name rota --title "Rota" --subdomain rota \
#     --module github.com/acme/rota --owner acme --repo rota --codeowner jsmith \
#     --data-class none --yes
set -euo pipefail

cd "$(dirname "$0")/.."

if [[ ! -f app.yaml ]] || ! grep -q '^name: starterapp$' app.yaml; then
  echo "init.sh: this copy has already been initialised (app.yaml no longer names starterapp)." >&2
  exit 1
fi

name="" title="" subdomain="" module="" owner="" repo="" codeowner="" data_class="" contact="" contact_email="" organisation="" yes=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --name) name="$2"; shift 2 ;;
    --title) title="$2"; shift 2 ;;
    --subdomain) subdomain="$2"; shift 2 ;;
    --module) module="$2"; shift 2 ;;
    --owner) owner="$2"; shift 2 ;;
    --repo) repo="$2"; shift 2 ;;
    --codeowner) codeowner="$2"; shift 2 ;;
    --data-class) data_class="$2"; shift 2 ;;
    --contact) contact="$2"; shift 2 ;;
    --contact-email) contact_email="$2"; shift 2 ;;
    --organisation) organisation="$2"; shift 2 ;;
    --yes) yes=1; shift ;;
    *) echo "init.sh: unknown option $1" >&2; exit 2 ;;
  esac
done

# Defaults from the git remote, when there is one.
remote="$(git remote get-url origin 2>/dev/null || true)"
if [[ "$remote" =~ github\.com[:/]([^/]+)/([^/.]+)(\.git)?$ ]]; then
  owner="${owner:-${BASH_REMATCH[1]}}"
  repo="${repo:-${BASH_REMATCH[2]}}"
fi

# Lower case, without bash 4 (macOS ships bash 3.2).
lc() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }

ask() { # ask VAR "question" "default"
  local var="$1" q="$2" def="${3:-}" ans
  if [[ -n "${!var}" ]]; then return; fi
  if [[ $yes -eq 1 ]]; then printf -v "$var" '%s' "$def"; return; fi
  read -r -p "$q${def:+ [$def]}: " ans
  printf -v "$var" '%s' "${ans:-$def}"
}

ask repo "GitHub repository name" ""
ask owner "GitHub owner (user or organisation)" ""
ask name "App name, used for the folder and service in the server repo (lower case, digits, hyphens)" "$(lc "$repo")"
ask title "The app's name as people see it" ""
ask subdomain "Subdomain the app is served at" "$name"
ask module "Go module path" "github.com/$owner/$repo"
# CODEOWNERS accepts a person or a team, never an organisation, so a
# repository under an organisation names the person who approves changes to
# the app's data class, connections and compliance record.
owner_type=""
if command -v gh >/dev/null 2>&1; then
  owner_type="$(gh api "users/$owner" --jq .type 2>/dev/null || true)"
fi
codeowner_default=""
[[ "$owner_type" == "User" ]] && codeowner_default="$owner"
ask codeowner "GitHub username of the person who approves changes to app.yaml and compliance/" "$codeowner_default"
ask data_class "Most sensitive information the app will hold: none, personal or health" "none"
ask contact "Your name, as the app's contact in its design docs" ""
ask contact_email "The address people should write to about the app" ""
ask organisation "The organisation the app belongs to, for the footer" ""

fail() { echo "init.sh: $*" >&2; exit 1; }
[[ "$name" =~ ^[a-z][a-z0-9-]*$ ]] || fail "the app name must be lower-case letters, digits and hyphens, starting with a letter"
[[ "$subdomain" =~ ^[a-z][a-z0-9-]*$ ]] || fail "the subdomain must be one lower-case label"
[[ -n "$title" && "$title" != *$'\n'* && "$title" != *'"'* ]] || fail "the title is required and must be one line without quotes"
[[ "$module" =~ ^[a-z0-9.-]+(/[A-Za-z0-9._-]+)+$ ]] || fail "the module path must look like github.com/owner/repo"
[[ "$owner" =~ ^[A-Za-z0-9-]+$ && "$repo" =~ ^[A-Za-z0-9._-]+$ ]] || fail "the GitHub owner and repository are required"
[[ "$codeowner" =~ ^[A-Za-z0-9-]+$ ]] || fail "the GitHub username of the person who approves changes is required (--codeowner)"
if command -v gh >/dev/null 2>&1; then
  codeowner_type="$(gh api "users/$codeowner" --jq .type 2>/dev/null || true)"
  [[ -z "$codeowner_type" || "$codeowner_type" == "User" ]] || fail "$codeowner is an organisation; CODEOWNERS needs a person's GitHub username"
fi
case "$data_class" in none|personal|health) ;; *) fail "the data class must be none, personal or health" ;; esac
oneline() { [[ -n "$1" && "$1" != *'"'* && "$1" != *:* && "$1" != *$'\n'* ]]; }
oneline "$contact" || fail "your name is required, on one line without quotes or colons"
[[ "$contact_email" =~ ^[^@[:space:]]+@[^@[:space:]]+\.[^@[:space:]]+$ ]] || fail "the contact address must be an email address"
oneline "$organisation" || fail "the organisation is required, on one line without quotes or colons"
# Names that take the app's name with underscores, such as the data volume
# and the member groups in the recipes, are renamed.
prefix="${name//-/_}"

if [[ $yes -ne 1 ]]; then
  echo
  echo "The app will be set up as follows."
  echo "  Name:        $name"
  echo "  Title:       $title"
  echo "  Address:     $subdomain.<the server's domain>"
  echo "  Module:      $module"
  echo "  Image:       ghcr.io/$(lc "$owner")/$(lc "$repo")"
  echo "  Approver:    @$codeowner (CODEOWNERS)"
  echo "  Data class:  $data_class"
  echo "  Contact:     $contact <$contact_email>, $organisation"
  read -r -p "Continue? [y/N] " ok
  [[ "$ok" =~ ^[Yy] ]] || fail "nothing has been changed"
fi

# Files that belong to the template, not to an app.
rm -rf docs/design-note.md testdata .github/workflows/template-selftest.yml

# Every text file, excluding vendored code and images.
files=()
while IFS= read -r -d '' f; do files+=("$f"); done < <(
  find . -type f \
    -not -path './.git/*' -not -path './internal/web/static/js/vendor/*' \
    -not -name '*.png' -not -name '*.woff2' -not -name 'init.sh' -print0)

export NAME="$name" TITLE="$title" SUBDOMAIN="$subdomain" MODULE="$module" \
  OWNER="$owner" IMAGE="ghcr.io/$(lc "$owner")/$(lc "$repo")" PREFIX="$prefix" DATA_CLASS="$data_class" \
  CONTACT="$contact" CONTACT_EMAIL="$contact_email" ORGANISATION="$organisation"
perl -0pi -e '
  s{github\.com/uppertoe/vps-app-template}{$ENV{MODULE}}g;
  s{starterapp_}{$ENV{PREFIX}_}g;
  s{starterapp}{$ENV{NAME}}g;
  s{Starter app}{$ENV{TITLE}}g;
  s{^subdomain: starter$}{subdomain: $ENV{SUBDOMAIN}}m;
  s{^data_class: none$}{data_class: $ENV{DATA_CLASS}}m;
  s{ghcr\.io/OWNER/REPO}{$ENV{IMAGE}}g;
' "${files[@]}"
# Your details in the design docs and the brand.
perl -pi -e 's{^contact: Your name$}{contact: $ENV{CONTACT}}; s{^decided-by: Your name$}{decided-by: $ENV{CONTACT}}' design-docs/_index.md
perl -pi -e 's{^organisation: .*$}{organisation: $ENV{ORGANISATION}}; s{^contact_email: .*$}{contact_email: $ENV{CONTACT_EMAIL}}' brand/brand.yaml
# The app's README replaces the template's, which describes starting an app.
mv docs/README.app.md README.md
# The template's approver is replaced by yours, in CODEOWNERS only.
CODEOWNER="$codeowner" perl -pi -e 's{\@uppertoe\b}{\@$ENV{CODEOWNER}}g' .github/CODEOWNERS

mv deploy/apps/starterapp "deploy/apps/$name"
mv "deploy/apps/$name/starterapp.caddy" "deploy/apps/$name/$name.caddy"

echo "Regenerating the Caddy snippet and the connections page."
go run ./cmd/server -caddy > "deploy/apps/$name/$name.caddy"
go run ./cmd/server -connections > design-docs/connections.md
echo "Running the tests."
go vet ./...
go test ./...

rm -- "$0"
echo
echo "The app is set up. Commit the result, then read AGENTS.md before adding features."
echo "Run it locally with: make run"
echo "When the app goes on a server, the platform owner turns on push to deploy with:"
echo "  gh secret set RENOVATE_DISPATCH_TOKEN -R $owner/$repo"
