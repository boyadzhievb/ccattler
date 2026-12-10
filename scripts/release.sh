#!/usr/bin/env bash
# Release bookkeeping script.
#
# Usage:
#   scripts/release.sh <milestone>[,<milestone>...] <tag>
#
# Examples:
#   scripts/release.sh M89 v1.17.0-beta
#   scripts/release.sh M266,M298 v1.111.0-beta    (a bundle: several milestones, one release)
#
# What it does:
#   1. Validates the milestone list, the tag, and that every milestone has
#      exactly one row in milestones.md; checks a clean tree and a free tag.
#      Nothing is written until every check has passed.
#   2. Updates CLAUDE.md status line (every milestone, in the order given)
#   3. Generates one changelog entry with one bullet per milestone, each from
#      its own milestones.md row
#   4. Moves the <Badge text="latest" /> marker to the new version
#   5. Commits all bookkeeping changes ("M266+M298: release bookkeeping for <tag>")
#   6. Creates an annotated git tag naming every milestone
#   7. Prints the push command
#
# A one-milestone release writes exactly what it wrote before bundles existed.
#
# After running, review with "git log --oneline -2" and "git diff HEAD~1",
# then push: git push origin master --tags

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CLAUDE_MD="${REPO_ROOT}/CLAUDE.md"
MILESTONES_MD="${REPO_ROOT}/milestones.md"
CHANGELOG_MD="${REPO_ROOT}/website/changelog.md"

# sed_in_place edits the last argument (a file) in place on GNU and BSD/macOS
# sed alike: `sed -i ''` works only on macOS, `-i.bak` on both.
sed_in_place() {
    local target_file="${*: -1}"
    sed -i.bak "$@" && rm -f "${target_file}.bak"
}

# join_with prints the items (second argument onwards) joined by the separator
# (first argument); one item prints unchanged.
join_with() {
    local separator="$1"
    local joined_text="$2"
    shift 2
    local item
    for item in "$@"; do
        joined_text+="${separator}${item}"
    done
    printf '%s' "$joined_text"
}

# --- Argument parsing ---

if [[ $# -lt 2 ]]; then
    echo "Usage: scripts/release.sh <milestone>[,<milestone>...] <tag>"
    echo "Example: scripts/release.sh M89 v1.17.0-beta"
    echo "Example: scripts/release.sh M266,M298 v1.111.0-beta"
    exit 1
fi

MILESTONE_LIST="$1"
TAG="$2"

# Validate the milestone list: M<number>, or several separated by commas
# (no spaces, no empty items).
if [[ ! "$MILESTONE_LIST" =~ ^M[0-9]+(,M[0-9]+)*$ ]]; then
    echo "Error: milestones must be M<number> or a comma-separated list (e.g. M89 or M266,M298), got: ${MILESTONE_LIST}"
    exit 1
fi

IFS=',' read -r -a MILESTONES <<< "$MILESTONE_LIST"

# Refuse a milestone named twice (a linear scan: a bundle holds a few milestones).
for ((outer_index = 0; outer_index < ${#MILESTONES[@]}; outer_index++)); do
    for ((inner_index = outer_index + 1; inner_index < ${#MILESTONES[@]}; inner_index++)); do
        if [[ "${MILESTONES[outer_index]}" == "${MILESTONES[inner_index]}" ]]; then
            echo "Error: ${MILESTONES[outer_index]} is named more than once in ${MILESTONE_LIST}"
            exit 1
        fi
    done
done

# Validate tag format (v followed by semver).
if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+ ]]; then
    echo "Error: tag must be in format v<major>.<minor>.<patch>[-suffix] (e.g. v1.17.0-beta), got: ${TAG}"
    exit 1
fi

# --- Look up exactly one milestones.md row per milestone ---

MILESTONE_TITLES=()     # "M89 — Template Conventions & Auto-Loading Values", in the order given
SHORT_TITLES=()         # "Template Conventions & Auto-Loading Values"
STATUS_NAMES=()         # "M89 — <short title>" for the CLAUDE.md status line
CHANGELOG_BULLETS=()    # "- **<short title>** (M89) — <row text>"

for MILESTONE in "${MILESTONES[@]}"; do
    ROW_COUNT=$(grep -c "^| ${MILESTONE} " "$MILESTONES_MD" 2>/dev/null || true)
    if [[ "${ROW_COUNT:-0}" -eq 0 ]]; then
        echo "Error: ${MILESTONE} not found in milestones.md"
        echo "Add the milestone row before running this script."
        exit 1
    fi
    if [[ "$ROW_COUNT" -gt 1 ]]; then
        echo "Error: ${MILESTONE} has ${ROW_COUNT} rows in milestones.md; it must have exactly one."
        exit 1
    fi
    MILESTONE_LINE=$(grep "^| ${MILESTONE} " "$MILESTONES_MD")

    # Extract milestone title: "M89 — Template Conventions & Auto-Loading Values"
    MILESTONE_TITLE=$(echo "$MILESTONE_LINE" | sed 's/^| \(M[0-9]* — [^|]*\) |.*/\1/' | sed 's/ *$//')

    # Extract milestone summary (third column).
    MILESTONE_SUMMARY=$(echo "$MILESTONE_LINE" | awk -F'|' '{print $4}' | sed 's/^ *//;s/ *$//')

    # The short title after the dash (e.g. "Template Conventions & Auto-Loading Values").
    SHORT_TITLE="${MILESTONE_TITLE#"${MILESTONE} — "}"

    MILESTONE_TITLES+=("$MILESTONE_TITLE")
    SHORT_TITLES+=("$SHORT_TITLE")
    STATUS_NAMES+=("${MILESTONE} — ${SHORT_TITLE}")
    CHANGELOG_BULLETS+=("- **${SHORT_TITLE}** (${MILESTONE}) — ${MILESTONE_SUMMARY}")

    echo "==> Milestone: ${MILESTONE_TITLE}"
    echo "==> Summary: ${MILESTONE_SUMMARY}"
done

echo "==> Tag: ${TAG}"
echo ""

# --- Check for uncommitted changes ---

if [[ -n "$(git status --porcelain)" ]]; then
    echo "Error: working tree is dirty. Commit or stash changes first."
    git status --short
    exit 1
fi

# --- Check tag doesn't already exist ---

if git rev-parse "$TAG" >/dev/null 2>&1; then
    echo "Error: tag ${TAG} already exists."
    exit 1
fi

# --- Texts naming every milestone, in the order given (one milestone: unchanged) ---

NEWLINE=$'\n'
STATUS_NAMES_TEXT=$(join_with "; " "${STATUS_NAMES[@]}")
DATE_LINE_TITLES=$(join_with "; " "${SHORT_TITLES[@]}")
CHANGELOG_BULLETS_TEXT=$(join_with "$NEWLINE" "${CHANGELOG_BULLETS[@]}")
COMMIT_SUBJECT_IDS=$(join_with "+" "${MILESTONES[@]}")
TAG_ANNOTATION=$(join_with "; " "${MILESTONE_TITLES[@]}")

# --- Update CLAUDE.md status line ---

echo "==> Updating CLAUDE.md..."

# Build new status line, escaping & and \ for sed replacement safety.
# Milestones are released in priority order, not number order (bug fixes get
# new numbers, e.g. M210 before M179), so the line names the release only and
# never claims a "M1–Mn complete" range.
NEW_STATUS="**Latest release:** ${STATUS_NAMES_TEXT} (${TAG}). Milestones ship in priority order, not number order; open ones are in milestones.md. Gates A–I resolved."
SAFE_STATUS=$(printf '%s' "$NEW_STATUS" | sed 's/[&\\/|]/\\&/g')

# Replace the existing status line (old "Completed through" or new format).
sed_in_place -E "s|^\*\*(Completed through\|Latest release):\*\*.*|${SAFE_STATUS}|" "$CLAUDE_MD"

# --- Update changelog ---

echo "==> Updating changelog..."

TODAY=$(date +%Y-%m-%d)

# Build the anchor ID: v1.17.0-beta -> v1-17-0-beta
ANCHOR_ID=$(echo "$TAG" | tr '.' '-')

# Remove <Badge text="latest" /> from the current latest entry.
sed_in_place 's/ <Badge type="tip" text="latest" \/>//' "$CHANGELOG_MD"

# Build the new changelog header.
CHANGELOG_HEADER="## ${TAG} <Badge type=\"tip\" text=\"latest\" /> {#${ANCHOR_ID}}"

# Create the new entry as a temp file, then prepend it.
TEMP_ENTRY=$(mktemp)
cat > "$TEMP_ENTRY" << ENTRY_EOF
${CHANGELOG_HEADER}

**${TODAY}** — ${DATE_LINE_TITLES}.

${CHANGELOG_BULLETS_TEXT}

---

ENTRY_EOF

# Insert after the "All notable releases" line (line 3).
sed_in_place "3r ${TEMP_ENTRY}" "$CHANGELOG_MD"
rm -f "$TEMP_ENTRY"

# --- Commit ---

echo "==> Committing bookkeeping..."

git add "$CLAUDE_MD" "$CHANGELOG_MD"
git commit -m "${COMMIT_SUBJECT_IDS}: release bookkeeping for ${TAG}

Update CLAUDE.md status, generate changelog entry from milestones.md."

# --- Tag ---

echo "==> Creating tag ${TAG}..."

git tag -a "$TAG" -m "${TAG_ANNOTATION}"

# --- Done ---

echo ""
echo "============================================"
echo "  Release ${TAG} ready!"
echo ""
echo "  Milestones: ${TAG_ANNOTATION}"
echo "  Commit:     $(git rev-parse --short HEAD)"
echo "  Tag:        ${TAG}"
echo ""
echo "  Review:"
echo "    git log --oneline -2"
echo "    git diff HEAD~1"
echo ""
echo "  Push:"
echo "    git push origin master --tags"
echo "============================================"
