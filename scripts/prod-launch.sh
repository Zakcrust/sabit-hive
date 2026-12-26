#!/usr/bin/env bash
# Put a release on its public hostname: Cloudflare DNS record, nginx site, Let's Encrypt certificate (certbot),
# then a check over HTTPS. Run it after `make prod-up`, on the server, as a user that can sudo.
#
#   make prod-launch ENV_FILE=.env.prod WITH_WEB=1            # every step
#   make prod-launch ENV_FILE=.env.prod STEP=dns|nginx|cert|check|render
#
# Reads from ENV_FILE only (not from the shell, which make fills with the dev .env): ORIGIN (https://<domain>, the
# hostname), API_PORT, WEB_PORT, CERTBOT_EMAIL, optional API_DOMAIN (a second hostname that serves only the API)
# and MAX_BODY (nginx client_max_body_size, default 10m). Reads the Cloudflare token from the environment or
# from .env.cloudflare (CF_ENV_FILE), never from ENV_FILE, because pm2 hands every ENV_FILE variable to the API.
# Every step can be run again: records are updated in place, the certificate is kept until it is due.
set -euo pipefail
shopt -s inherit_errexit

cd "$(dirname "$0")/.."
step="${1:-all}"
env_file="${ENV_FILE:-.env.prod}"
cf_env_file="${CF_ENV_FILE:-.env.cloudflare}"
tmpl="infra/nginx/app.conf.tmpl"
webroot="/var/www/certbot"
cf_api="${CF_API_BASE:-https://api.cloudflare.com/client/v4}"
dns_wait="${DNS_WAIT_SECONDS:-300}"

die() { echo "prod-launch: $*" >&2; exit 1; }
say() { echo "==> $*"; }

[ -f "$env_file" ] || die "missing $env_file (copy .env.prod.example)"
# Read only the keys this script needs; the env file is not sourced, so nothing in it is executed.
envval() { { grep -E "^$1=" "$env_file" || true; } | tail -1 | cut -d= -f2- | sed -e 's/^["'\'']//' -e 's/["'\'']$//'; }
ORIGIN="$(envval ORIGIN)"
API_PORT="$(envval API_PORT)"; API_PORT="${API_PORT:-8080}"
WEB_PORT="$(envval WEB_PORT)"; WEB_PORT="${WEB_PORT:-3000}"
API_DOMAIN="$(envval API_DOMAIN)"
CERTBOT_EMAIL="$(envval CERTBOT_EMAIL)"
MAX_BODY="$(envval MAX_BODY)"; MAX_BODY="${MAX_BODY:-10m}"
WITH_WEB="${WITH_WEB:-}"

case "$ORIGIN" in
  https://*) ;;
  *) die "ORIGIN in $env_file must be the public https URL, for example ORIGIN=https://app.example.com (it is '$ORIGIN')" ;;
esac
DOMAIN="${ORIGIN#https://}"; DOMAIN="${DOMAIN%%/*}"
case "$DOMAIN" in *:*) die "ORIGIN must not name a port: nginx serves 443" ;; esac
host_re='^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$'
[[ "$DOMAIN" =~ $host_re ]] || die "'$DOMAIN' is not a hostname"
[ -z "$API_DOMAIN" ] || [[ "$API_DOMAIN" =~ $host_re ]] || die "API_DOMAIN '$API_DOMAIN' is not a hostname"
[[ "$API_PORT" =~ ^[0-9]+$ && "$WEB_PORT" =~ ^[0-9]+$ ]] || die "API_PORT and WEB_PORT must be numbers"
[[ "$MAX_BODY" =~ ^[0-9]+[kmg]?$ ]] || die "MAX_BODY '$MAX_BODY' must look like 10m"
SLUG="$(echo "$DOMAIN" | tr -c 'a-z0-9\n' '_')"
names=("$DOMAIN"); [ -n "$API_DOMAIN" ] && names+=("$API_DOMAIN")
site="/etc/nginx/sites-available/$DOMAIN"

# render <http|tls> prints the nginx site. The http stage has only port 80 (for the first certificate).
render() {
  STAGE="$1" DOMAIN="$DOMAIN" API_DOMAIN="$API_DOMAIN" API_PORT="$API_PORT" WEB_PORT="$WEB_PORT" SLUG="$SLUG" \
    MAX_BODY="$MAX_BODY" WITH_WEB="$WITH_WEB" python3 - "$tmpl" <<'PY'
import os, re, sys
e = os.environ
t = open(sys.argv[1]).read()
def block(text, name, keep):
    pat = re.compile(r"\{\{%s_BEGIN\}\}\n(.*?)\{\{%s_END\}\}\n" % (name, name), re.S)
    return pat.sub(lambda m: m.group(1) if keep else "", text)
tls = e["STAGE"] == "tls"
t = block(t, "TLS", tls)
t = block(t, "API", tls and bool(e["API_DOMAIN"]))
web = bool(e["WITH_WEB"])
vals = {
    "DOMAIN": e["DOMAIN"], "API_DOMAIN": e["API_DOMAIN"], "API_PORT": e["API_PORT"], "SLUG": e["SLUG"],
    "MAX_BODY": e["MAX_BODY"], "STAGE": e["STAGE"],
    "SERVER_NAMES": " ".join(n for n in (e["DOMAIN"], e["API_DOMAIN"]) if n),
    "ROOT_PORT": e["WEB_PORT"] if web else e["API_PORT"],
    "ROOT_UPSTREAM_NOTE": ("the SvelteKit server (127.0.0.1:%s)" % e["WEB_PORT"]) if web else "the API too (no web app: WITH_WEB is not set)",
}
out = re.sub(r"\{\{([A-Z_]+)\}\}", lambda m: vals[m.group(1)], t)
sys.stdout.write(re.sub(r"\n{3,}", "\n\n", out))
PY
}

# ---------- Cloudflare ----------

cf_token() {
  if [ -z "${CLOUDFLARE_API_TOKEN:-}" ] && [ -f "$cf_env_file" ]; then
    CLOUDFLARE_API_TOKEN="$({ grep -E '^CLOUDFLARE_API_TOKEN=' "$cf_env_file" || true; } | tail -1 | cut -d= -f2-)"
    CLOUDFLARE_ZONE_ID="${CLOUDFLARE_ZONE_ID:-$({ grep -E '^CLOUDFLARE_ZONE_ID=' "$cf_env_file" || true; } | tail -1 | cut -d= -f2-)}"
  fi
  [ -n "${CLOUDFLARE_API_TOKEN:-}" ] || die "no Cloudflare token: set CLOUDFLARE_API_TOKEN or put it in $cf_env_file (copy .env.cloudflare.example). It needs Zone:DNS:Edit on the domain's zone."
}

# cf <method> <path> [json] prints the response body and fails unless Cloudflare says success.
cf() {
  local body
  body="$(curl -sS -X "$1" "$cf_api$2" -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" -H "Content-Type: application/json" ${3:+--data "$3"})" \
    || die "Cloudflare $1 $2: request failed"
  if ! echo "$body" | jq -e '.success == true' >/dev/null 2>&1; then
    die "Cloudflare $1 $2: $(echo "$body" | jq -c '.errors // .' 2>/dev/null || echo "$body")"
  fi
  echo "$body"
}

# zone_id finds the zone that holds the domain: the longest zone name the domain ends with.
zone_id() {
  if [ -n "${CLOUDFLARE_ZONE_ID:-}" ]; then echo "$CLOUDFLARE_ZONE_ID"; return; fi
  local d="$DOMAIN" id
  while [[ "$d" == *.* ]]; do
    id="$(cf GET "/zones?name=$d" | jq -r '.result[0].id // empty')"
    if [ -n "$id" ]; then echo "$id"; return; fi
    d="${d#*.}"
  done
  die "no Cloudflare zone this token can see holds $DOMAIN"
}

server_ip() {
  if [ -n "${SERVER_IP:-}" ]; then echo "$SERVER_IP"; return; fi
  local ip
  ip="$(curl -4 -sS --max-time 10 https://1.1.1.1/cdn-cgi/trace | sed -n 's/^ip=//p')"
  [[ "$ip" =~ ^[0-9]+(\.[0-9]+){3}$ ]] || die "cannot find this server's public IPv4: set SERVER_IP"
  echo "$ip"
}

# upsert_a <name> <ip> <proxied> creates or updates the A record and prints its id.
upsert_a() {
  local zone="$ZONE" name="$1" ip="$2" proxied="$3" rec id cur
  rec="$(cf GET "/zones/$zone/dns_records?type=A&name=$name")"
  id="$(echo "$rec" | jq -r '.result[0].id // empty')"
  if [ -z "$id" ] && [ "$(cf GET "/zones/$zone/dns_records?type=CNAME&name=$name" | jq '.result | length')" != 0 ]; then
    die "$name is a CNAME in Cloudflare: remove it or point it here yourself"
  fi
  local data
  data="$(jq -nc --arg n "$name" --arg ip "$ip" --argjson p "$proxied" '{type:"A",name:$n,content:$ip,ttl:1,proxied:$p,comment:"sabit prod-launch"}')"
  if [ -z "$id" ]; then
    cf POST "/zones/$zone/dns_records" "$data" | jq -r '.result.id'
    say "DNS: created A $name -> $ip (proxied: $proxied)" >&2
  else
    cur="$(echo "$rec" | jq -r '.result[0].content + " " + (.result[0].proxied|tostring)')"
    if [ "$cur" != "$ip $proxied" ]; then
      cf PATCH "/zones/$zone/dns_records/$id" "$data" >/dev/null
      say "DNS: updated A $name -> $ip (proxied: $proxied), was $cur" >&2
    else
      say "DNS: A $name -> $ip (proxied: $proxied) already set" >&2
    fi
    echo "$id"
  fi
}

# wait_dns <name> <ip> waits until a public resolver answers with ip (a DNS-only record).
wait_dns() {
  local name="$1" ip="$2" waited=0
  until dig +short A "$name" @1.1.1.1 | grep -qx "$ip"; do
    [ "$waited" -ge "$dns_wait" ] && die "$name does not resolve to $ip after ${dns_wait}s"
    sleep 5; waited=$((waited + 5))
  done
  say "DNS: $name resolves to $ip"
}

do_dns() {
  local proxied="${1:-false}"
  cf_token
  ZONE="$(zone_id)"
  local ip; ip="$(server_ip)"
  for n in "${names[@]}"; do upsert_a "$n" "$ip" "$proxied" >/dev/null; done
  if [ "$proxied" = false ]; then
    for n in "${names[@]}"; do wait_dns "$n" "$ip"; done
  fi
}

ssl_mode_hint() {
  local mode
  mode="$(curl -sS "$cf_api/zones/$ZONE/settings/ssl" -H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" | jq -r '.result.value // empty' 2>/dev/null || true)"
  case "$mode" in
    strict) say "Cloudflare SSL mode is Full (strict)" ;;
    "") echo "Note: could not read the zone's SSL mode (the token has no Zone Settings Read). It must be Full (strict)." ;;
    *) echo "WARNING: the zone's SSL mode is '$mode'. Set it to Full (strict) in Cloudflare (SSL/TLS, Overview); this script does not change it because it applies to the whole zone." ;;
  esac
}

# ---------- nginx and certbot (sudo) ----------

install_site() {
  local stage="$1" tmp
  tmp="$(mktemp)"
  render "$stage" > "$tmp"
  if sudo test -f "$site" && ! sudo grep -q "SABIT-PROD-LAUNCH" "$site"; then
    rm -f "$tmp"
    die "$site exists and was not written by this script. Move it away (or merge it into $tmpl) and run again."
  fi
  sudo mkdir -p "$webroot"
  if sudo test -f "$site"; then sudo cp "$site" "$site.bak"; fi
  sudo install -m 644 "$tmp" "$site"
  rm -f "$tmp"
  sudo ln -sfn "../sites-available/$DOMAIN" "/etc/nginx/sites-enabled/$DOMAIN"
  local out
  if ! out="$(sudo nginx -t 2>&1)"; then
    if sudo test -f "$site.bak"; then sudo mv "$site.bak" "$site"; else sudo rm -f "$site" "/etc/nginx/sites-enabled/$DOMAIN"; fi
    echo "$out" >&2
    die "nginx -t failed with the new site; the previous file is restored"
  fi
  sudo systemctl reload nginx
  say "nginx: $site installed ($stage stage) and reloaded"
}

have_cert() { sudo test -f "/etc/letsencrypt/live/$DOMAIN/fullchain.pem"; }

do_cert() {
  [ -n "$CERTBOT_EMAIL" ] || die "set CERTBOT_EMAIL in $env_file (Let's Encrypt sends expiry warnings there)"
  local args=(certonly --webroot -w "$webroot" --cert-name "$DOMAIN" --non-interactive --agree-tos -m "$CERTBOT_EMAIL"
    --keep-until-expiring --expand --deploy-hook "systemctl reload nginx")
  for n in "${names[@]}"; do args+=(-d "$n"); done
  sudo certbot "${args[@]}"
  have_cert || die "certbot finished but /etc/letsencrypt/live/$DOMAIN/fullchain.pem is missing"
  say "TLS: certificate for ${names[*]} is in /etc/letsencrypt/live/$DOMAIN (renewed by the certbot timer, nginx reloads after renewal)"
}

do_check() {
  local ok=1 code
  for path in /v1/health $([ -n "$WITH_WEB" ] && echo /healthz); do
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 15 "https://$DOMAIN$path" || true)"
    if [ "$code" = 200 ]; then say "check: https://$DOMAIN$path 200"; else echo "check FAILED: https://$DOMAIN$path returned $code" >&2; ok=0; fi
  done
  if [ -n "$API_DOMAIN" ]; then
    code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 15 "https://$API_DOMAIN/v1/health" || true)"
    if [ "$code" = 200 ]; then say "check: https://$API_DOMAIN/v1/health 200"; else echo "check FAILED: https://$API_DOMAIN/v1/health returned $code" >&2; ok=0; fi
  fi
  [ "$ok" = 1 ] || die "the site is not answering: make prod-ps, make prod-logs, sudo tail /var/log/nginx/error.log"
}

preflight() {
  for c in curl jq dig python3 nginx certbot sudo; do
    command -v "$c" >/dev/null || die "$c is not installed"
  done
  local code
  code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:$API_PORT/v1/health" || true)"
  [ "$code" = 200 ] || die "the API does not answer on 127.0.0.1:$API_PORT/v1/health ($code): run make prod-up first"
  if [ -n "$WITH_WEB" ]; then
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:$WEB_PORT/healthz" || true)"
    [ "$code" = 200 ] || die "the web app does not answer on 127.0.0.1:$WEB_PORT/healthz ($code): run make prod-up WITH_WEB=1 first"
  fi
  grep -qE '^PUBLIC_API_BASE_URL=$' "$env_file" || echo "Note: PUBLIC_API_BASE_URL in $env_file is not empty; the site serves /v1/ on its own origin, so leave it empty unless you know why."
  sudo -v || die "this needs sudo for nginx and certbot"
}

case "$step" in
  render)
    render "${2:-tls}" ;;
  dns)
    do_dns "${CF_PROXIED:-true}" ;;
  nginx)
    if have_cert; then install_site tls; else install_site http; fi ;;
  cert)
    have_cert || install_site http
    do_cert; install_site tls ;;
  check)
    do_check ;;
  all)
    preflight
    say "launching ${names[*]} (API 127.0.0.1:$API_PORT${WITH_WEB:+, web 127.0.0.1:$WEB_PORT})"
    # DNS-only first, so Let's Encrypt reaches this server directly for the first certificate.
    if have_cert; then do_dns "${CF_PROXIED:-true}"; else do_dns false; fi
    if have_cert; then install_site tls; else install_site http; do_cert; install_site tls; fi
    if [ "${CF_PROXIED:-true}" = true ]; then do_dns true; ssl_mode_hint; fi
    do_check
    say "done: $ORIGIN" ;;
  *)
    die "unknown step '$step' (all, dns, nginx, cert, check, render)" ;;
esac
