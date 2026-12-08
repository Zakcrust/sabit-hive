#!/usr/bin/env bash
# Traceability gate. Fails when an approved or implemented requirement is not
# linked to its mockups, API operations and tests, or when the OpenAPI file
# references a requirement that does not exist.
#
# Rules per requirement docs/requirements/REQ-###-*.md with status approved|implemented:
#   1. file name id equals front matter id
#   2. no TBD-critical left
#   3. every MK-### in "## Mockups" exists under docs/design/mockups/
#      (a requirement with no MK-### must say "waived" or "none" in that section)
#   4. every operationId in "## API" exists in openapi.yaml with x-requirement = this REQ
#   5. at least one test file references the REQ (REQ###, REQ-###; e.g. TestX_REQ001_...)
# Global:
#   6. every x-requirement in openapi.yaml points to an existing REQ file (REQ-000 excepted)
#
#   7. (warning only) every implemented REQ appears in a docs/user page's reqs:
# Draft requirements are skipped. Tests are matched per requirement, not per AC.
set -uo pipefail
cd "$(dirname "$0")/.."

REQ_DIR=docs/requirements
SPEC=docs/api/openapi.yaml
MOCK_DIR=docs/design/mockups
fail=0
checked=0

err() { echo "FAIL  $1"; fail=1; }

front() { # front <file> <key>: value from the YAML front matter, comment stripped
  awk -v k="$2" '
    NR==1 && $0!="---" {exit}
    NR>1 && $0=="---" {exit}
    $0 ~ "^"k":" { sub("^"k":[ \t]*",""); sub("[ \t]*#.*$",""); print; exit }' "$1"
}

section() { # section <file> <heading>: body of "## heading" up to the next "## "
  awk -v h="## $2" '$0==h {on=1; next} /^## / {on=0} on' "$1"
}

# operationId -> x-requirement pairs from the spec ("opId REQ-###" per line)
ops=$(awk '
  /^[ ]*operationId:/ { if (id!="") print id, (req==""?"-":req); id=$2; req=""; next }
  /^[ ]*x-requirement:/ { req=$2 }
  END { if (id!="") print id, (req==""?"-":req) }' "$SPEC")

test_files() {
  find backend frontend/src frontend/tests -type f \
    \( -name '*_test.go' -o -name '*.spec.ts' -o -name '*.test.ts' -o -name '*.e2e.ts' \) \
    -not -path '*/node_modules/*' 2>/dev/null || true
}

for f in "$REQ_DIR"/REQ-[0-9]*.md; do
  [ -e "$f" ] || continue
  id=$(front "$f" id)
  status=$(front "$f" status | awk '{print $1}')
  case "$status" in approved|implemented) ;; *) continue ;; esac
  checked=$((checked+1))
  num=${id#REQ-}
  base=$(basename "$f")

  [[ "$base" == "$id"-* || "$base" == "$id.md" ]] || err "$base: file name does not start with front matter id $id"

  if grep -q 'TBD-critical' <(section "$f" "Open questions"); then
    err "$id: TBD-critical is still open"
  fi

  mocks=$(section "$f" "Mockups" | grep -oE 'MK-[0-9]+' | sort -u)
  if [ -z "$mocks" ]; then
    section "$f" "Mockups" | grep -qiE 'waived|none' || err "$id: no MK-### in Mockups and no 'waived' or 'none' note"
  else
    for m in $mocks; do
      compgen -G "$MOCK_DIR/$m-*" >/dev/null || err "$id: mockup $m not found in $MOCK_DIR"
    done
  fi

  api=$(section "$f" "API" | grep -oE '`[A-Za-z][A-Za-z0-9]*`' | tr -d '`' | sort -u)
  if [ -z "$api" ]; then
    section "$f" "API" | grep -qiE '\bnone\b|waived' || err "$id: API section lists no operationId and has no 'none' note"
  else
    for op in $api; do
      owner=$(echo "$ops" | awk -v o="$op" '$1==o {print $2}')
      if [ -z "$owner" ]; then err "$id: operationId $op not in $SPEC"
      elif [ "$owner" != "$id" ]; then err "$id: operation $op has x-requirement $owner"; fi
    done
  fi

  if ! { test_files | xargs grep -lE "REQ[-_]?${num}([^0-9]|\$)" 2>/dev/null | grep -q .; }; then
    err "$id: no test references it (name tests like TestX_REQ${num}_...)"
  fi
done

for r in $(echo "$ops" | awk '$2!="-" {print $2}' | sort -u); do
  [ "$r" = "REQ-000" ] && continue
  compgen -G "$REQ_DIR/$r-*.md" >/dev/null || [ -e "$REQ_DIR/$r.md" ] || err "$SPEC: x-requirement $r has no file in $REQ_DIR"
done
echo "$ops" | awk '$2=="-" {print "FAIL  " $1 ": operation has no x-requirement"}' | grep . && fail=1

# Warning only: implemented requirements should appear in some docs/user page.
for f in "$REQ_DIR"/REQ-[0-9]*.md; do
  [ -e "$f" ] || continue
  [ "$(front "$f" status | awk '{print $1}')" = "implemented" ] || continue
  id=$(front "$f" id)
  grep -rqE "reqs:.*$id([^0-9]|\$)" docs/user --include='*.md' --exclude-dir=_templates 2>/dev/null \
    || echo "WARN  $id is implemented but no page in docs/user lists it (post-UAT docs pending)"
done

if [ $fail -eq 0 ]; then echo "trace-check OK ($checked requirement(s) checked)"; fi
exit $fail
