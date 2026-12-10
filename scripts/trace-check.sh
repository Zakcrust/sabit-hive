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
#   Rules 3 to 5 wait for the work that produces them. The stage of a requirement is the furthest stage of the
#   backlog items whose req: names it (docs/backlog/BL-*.md). Rule 3 applies from stage api (mockups are drawn),
#   rule 4 from build (the contract is merged), rule 5 from verify (the build added tests). An implemented
#   requirement, or one no item names, gets every rule. So an approved requirement for an item still in spec,
#   mockup or build does not fail the gate for another item.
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

# Stage order of the backlog (docs/backlog/_template.md).
STAGES="spec mockup api build verify uat userdocs done"
stage_rank() { local i=0 s; for s in $STAGES; do [ "$s" = "$1" ] && { echo $i; return; }; i=$((i+1)); done; echo -1; }
RANK_API=$(stage_rank api); RANK_BUILD=$(stage_rank build); RANK_VERIFY=$(stage_rank verify); RANK_DONE=$(stage_rank done)

# "REQ-### rank" per line: the furthest stage of the work items naming each requirement. Attachments
# (ids ending in -report) are not work items. A done item counts as done whatever its stage line says.
req_ranks=$(for b in docs/backlog/BL-*.md; do
  [ -e "$b" ] || continue
  bid=$(front "$b" id); case "$bid" in *-report) continue ;; esac
  st=$(front "$b" stage); [ "$(front "$b" status)" = "done" ] && st=done
  r=$(stage_rank "$st"); [ "$r" -ge 0 ] || continue
  front "$b" req | grep -oE 'REQ-[0-9]+' | sed "s/\$/ $r/"
done | awk '{ if (!($1 in m) || $2 > m[$1]) m[$1] = $2 } END { for (k in m) print k, m[k] }')
deferred=""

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
  rank=$(echo "$req_ranks" | awk -v r="$id" '$1==r {print $2}')
  if [ "$status" = "implemented" ] || [ -z "$rank" ]; then rank=$RANK_DONE; fi
  if [ "$rank" -lt "$RANK_VERIFY" ]; then deferred="$deferred $id"; fi
  base=$(basename "$f")

  [[ "$base" == "$id"-* || "$base" == "$id.md" ]] || err "$base: file name does not start with front matter id $id"

  if grep -q 'TBD-critical' <(section "$f" "Open questions"); then
    err "$id: TBD-critical is still open"
  fi

  mocks=$(section "$f" "Mockups" | grep -oE 'MK-[0-9]+' | sort -u)
  if [ "$rank" -lt "$RANK_API" ]; then
    : # mockups are drawn at the mockup stage
  elif [ -z "$mocks" ]; then
    section "$f" "Mockups" | grep -qiE 'waived|none' || err "$id: no MK-### in Mockups and no 'waived' or 'none' note"
  else
    for m in $mocks; do
      compgen -G "$MOCK_DIR/$m-*" >/dev/null || err "$id: mockup $m not found in $MOCK_DIR"
    done
  fi

  api=$(section "$f" "API" | grep -oE '`[A-Za-z][A-Za-z0-9]*`' | tr -d '`' | sort -u)
  if [ "$rank" -lt "$RANK_BUILD" ]; then
    : # the contract is merged at the api stage
  elif [ -z "$api" ]; then
    section "$f" "API" | grep -qiE '\bnone\b|waived' || err "$id: API section lists no operationId and has no 'none' note"
  else
    for op in $api; do
      owner=$(echo "$ops" | awk -v o="$op" '$1==o {print $2}')
      if [ -z "$owner" ]; then err "$id: operationId $op not in $SPEC"
      elif [ "$owner" != "$id" ]; then err "$id: operation $op has x-requirement $owner"; fi
    done
  fi

  if [ "$rank" -ge "$RANK_VERIFY" ] && ! { test_files | xargs grep -lE "REQ[-_]?${num}([^0-9]|\$)" 2>/dev/null | grep -q .; }; then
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

[ -n "$deferred" ] && echo "NOTE  not built yet, some links not checked:$deferred"
if [ $fail -eq 0 ]; then echo "trace-check OK ($checked requirement(s) checked)"; fi
exit $fail
