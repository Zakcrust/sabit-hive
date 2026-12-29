#!/usr/bin/env bash
# Put a release on its public hostname: Cloudflare DNS record, nginx site, Let's Encrypt certificate (certbot),
# then a check over HTTPS. Run it after `make prod-up`, on the server, as a user that can sudo.
#
#   make prod-launch ENV_FILE=.env.prod WITH_WEB=1            # every step
#   make prod-launch ENV_FILE=.env.prod STEP=dns|nginx|cert|check|render
#
# Reads from ENV_FILE only (not from the shell, which make fills with the dev .env): ORIGIN (https://<domain>, the
# hostname), API_PORT, WEB_PORT, CERTBOT_EMAIL, optional API_DOMAIN (a second hostname that serves only the API)
# and MAX_BODY (nginx client_max_body_size, default 10m).
#
# The Cloudflare token (and SERVER_IP, optional) is read from, in order: the environment (CLOUDFLARE_API_TOKEN),
# the file named by CF_ENV_FILE, .env.cloudflare in the project, and the hive's own file
# ~/.config/sabit-hive/cloudflare.env, which the Sabit Hive monitor writes (More, Production). It is never read
# from ENV_FILE, because pm2 hands every ENV_FILE variable to the API.
#
# PROD_ROOT runs the script for another project folder: the hive runs it that way, so a project does not need a
# copy of this script.
# Every step can be run again: records are updated in place, the certificate is kept until it is due.
set -euo pipefail
shopt -s inherit_errexit

self_root="$(cd "$(dirname "$0")/.." && pwd)"
cd "${PROD_ROOT:-$self_root}"
step="${1:-all}"
env_file="${ENV_FILE:-.env.prod}"
hive_cf_file="${XDG_CONFIG_HOME:-$HOME/.config}/sabit-hive/cloudflare.env"
if [ -n "${CF_ENV_FILE:-}" ]; then cf_env_file="$CF_ENV_FILE"
elif [ -f .env.cloudflare ]; then cf_env_file=".env.cloudflare"
else cf_env_file="$hive_cf_file"; fi
tmpl="${PROD_TMPL:-$self_root/infra/nginx/app.conf.tmpl}"
[ -f "$tmpl" ] || tmpl="infra/nginx/app.conf.tmpl"
webroot="${WEBROOT:-/var/www/certbot}"
# Where root commands run and where nginx and Let's Encrypt keep their files. The overrides exist for tests.
SUDO="${SUDO-sudo}"
nginx_dir="${NGINX_DIR:-/etc/nginx}"
nginx_bin="${NGINX_BIN:-nginx}"
nginx_reload="${NGINX_RELOAD:-systemctl reload nginx}"
le_dir="${LE_DIR:-/etc/letsencrypt}"
certbot_bin="${CERTBOT_BIN:-certbot}"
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
PROXY_TIMEOUT="$(envval PROXY_TIMEOUT)"; PROXY_TIMEOUT="${PROXY_TIMEOUT:-60s}"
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
[[ "$PROXY_TIMEOUT" =~ ^[0-9]+[sm]?$ ]] || die "PROXY_TIMEOUT '$PROXY_TIMEOUT' must look like 60s or 10m"
SLUG="$(echo "$DOMAIN" | tr -c 'a-z0-9\n' '_')"
# A variable name: sabit_up_ and 8 hex digits of the domain (nginx refuses names over 46 characters).
UPVAR="sabit_up_$(printf %s "$DOMAIN" | sha1sum | cut -c1-8)"
names=("$DOMAIN"); [ -n "$API_DOMAIN" ] && names+=("$API_DOMAIN")
for n in "${names[@]}"; do
  [ "${#n}" -le 46 ] || echo "Note: $n is ${#n} characters. nginx may refuse server names over about 46 with its default server_names_hash_bucket_size 64: if nginx -t says so, set server_names_hash_bucket_size 128; in the http block of nginx.conf." >&2
done
site="$nginx_dir/sites-available/$DOMAIN"

# render <http|tls> prints the nginx site. The http stage has only port 80 (for the first certificate).
render() {
  STAGE="$1" DOMAIN="$DOMAIN" API_DOMAIN="$API_DOMAIN" API_PORT="$API_PORT" WEB_PORT="$WEB_PORT" SLUG="$SLUG" UPVAR="$UPVAR" \
    MAX_BODY="$MAX_BODY" PROXY_TIMEOUT="$PROXY_TIMEOUT" WITH_WEB="$WITH_WEB" python3 - "$tmpl" <<'PY'
import os, re, sys
e = os.environ
t = open(sys.argv[1]).read()
def block(text, name, keep):
    pat = re.compile(r"\{\{%s_BEGIN\}\}\n(.*?)\{\{%s_END\}\}\n" % (name, name), re.S)
    return pat.sub(lambda m: m.group(1) if keep else "", text)
def mb(v):
    n = int("".join(c for c in v if c.isdigit()) or 0)
    return n * {"k": 1 / 1024, "m": 1, "g": 1024}.get(v[-1:], 1 / (1024 * 1024))
def upload_lines(v):
    # A body over 50 MB is an upload: stream it to the API instead of spooling it to nginx's temp folder first.
    return "        proxy_request_buffering off;\n" if mb(v) > 50 else ""
tls = e["STAGE"] == "tls"
t = block(t, "TLS", tls)
t = block(t, "API", tls and bool(e["API_DOMAIN"]))
web = bool(e["WITH_WEB"])
vals = {
    "DOMAIN": e["DOMAIN"], "API_DOMAIN": e["API_DOMAIN"], "API_PORT": e["API_PORT"], "SLUG": e["SLUG"], "UPVAR": e["UPVAR"],
    "MAX_BODY": e["MAX_BODY"], "STAGE": e["STAGE"], "PROXY_TIMEOUT": e["PROXY_TIMEOUT"],
    "UPLOAD_LINES": upload_lines(e["MAX_BODY"]),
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
  [ -n "${CLOUDFLARE_API_TOKEN:-}" ] || die "no Cloudflare token: set it in the Sabit Hive monitor (More, Production), or put CLOUDFLARE_API_TOKEN in $cf_env_file. It needs Zone: Read and DNS: Edit on the domain's zone."
  SERVER_IP="${SERVER_IP:-$({ grep -E '^SERVER_IP=' "$cf_env_file" 2>/dev/null || true; } | tail -1 | cut -d= -f2-)}"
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
  local stage="$1" tmp out
  # A copy of the old file must never sit in sites-available or conf.d: some servers include everything in there
  # (include /etc/nginx/sites-available/*), and two copies of one site declare its limit_req_zone twice.
  local backup_dir="$nginx_dir/sabit-launch-backup" backup="$nginx_dir/sabit-launch-backup/$DOMAIN"
  tmp="$(mktemp)"
  render "$stage" > "$tmp"
  if $SUDO test -f "$site" && ! $SUDO grep -q "SABIT-PROD-LAUNCH" "$site"; then
    rm -f "$tmp"
    die "$site exists and was not written by this script. Move it away (or merge it into $tmpl) and run again."
  fi
  # An earlier version of this script left $site.bak next to the site. It is ours if it carries the marker.
  if $SUDO test -f "$site.bak" && $SUDO grep -q "SABIT-PROD-LAUNCH" "$site.bak"; then $SUDO rm -f "$site.bak"; fi
  $SUDO mkdir -p "$webroot" "$backup_dir"
  local had=""
  if $SUDO test -f "$site"; then $SUDO cp "$site" "$backup"; had=1; fi
  $SUDO install -m 644 "$tmp" "$site"
  rm -f "$tmp"
  if [ -d "$nginx_dir/sites-enabled" ]; then $SUDO ln -sfn "../sites-available/$DOMAIN" "$nginx_dir/sites-enabled/$DOMAIN"; fi
  if ! out="$($SUDO "$nginx_bin" -t 2>&1)"; then
    if [ -n "$had" ]; then $SUDO cp "$backup" "$site"; else $SUDO rm -f "$site" "$nginx_dir/sites-enabled/$DOMAIN"; fi
    echo "$out" >&2
    # Does nginx accept the server as it was before this launch? If not, the fault is not in this site.
    if again="$($SUDO "$nginx_bin" -t 2>&1)"; then
      die "nginx -t failed with the new site; the previous file is restored"
    fi
    echo "$again" >&2
    die "nginx -t also fails with the previous site, so the fault is in the server's other nginx files, not in this launch. The previous file is restored. Find it with: sudo $nginx_bin -t, and for a variable name that is too long: sudo $nginx_bin -T | grep -oE '\\\$[A-Za-z0-9_]{44,}' | sort -u"
  fi
  $SUDO $nginx_reload
  say "nginx: $site installed ($stage stage) and reloaded"
}

have_cert() { $SUDO test -f "$le_dir/live/$DOMAIN/fullchain.pem"; }

do_cert() {
  [ -n "$CERTBOT_EMAIL" ] || die "set CERTBOT_EMAIL in $env_file (Let's Encrypt sends expiry warnings there)"
  local args=(certonly --webroot -w "$webroot" --cert-name "$DOMAIN" --non-interactive --agree-tos -m "$CERTBOT_EMAIL"
    --keep-until-expiring --expand --deploy-hook "systemctl reload nginx")
  for n in "${names[@]}"; do args+=(-d "$n"); done
  $SUDO "$certbot_bin" "${args[@]}"
  have_cert || die "certbot finished but $le_dir/live/$DOMAIN/fullchain.pem is missing"
  say "TLS: certificate for ${names[*]} is in $le_dir/live/$DOMAIN (renewed by the certbot timer, nginx reloads after renewal)"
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
  for c in curl jq dig python3 "$nginx_bin" "$certbot_bin" ${SUDO:+sudo}; do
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
  [ -z "$SUDO" ] || $SUDO -v || die "this needs sudo for nginx and certbot"
}

case "$step" in
  render)
    render "${2:-tls}" ;;
  dns)
    do_dns "${CF_PROXIED:-true}" ;;
  proxy)
    cf_token; ZONE="$(zone_id)"; ip="$(server_ip)"
    for n in "${names[@]}"; do upsert_a "$n" "$ip" true >/dev/null; done
    ssl_mode_hint ;;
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
    die "unknown step '$step' (all, dns, proxy, nginx, cert, check, render)" ;;
esac
