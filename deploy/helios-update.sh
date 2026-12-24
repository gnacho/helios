#!/bin/sh
# helios-update.sh — aplica (o comprueba con --check) la última release ESTABLE de Helios.
#
# Layout en el CT:
#   /opt/helios/
#     server/helios-go   → BINARIO (se sustituye en cada update)
#     server/.env        → configuración (NUNCA se toca)
#     public/            → OBSOLETO: los estáticos (favicon, manifest, sw.js)
#                          viajan dentro del binario desde la retirada del SPA
#     data/              → SQLite, avatares, imágenes (NUNCA se toca)
#     .release-id        → versión instalada (fuente de verdad de /api/update/status)
#
# Assets del release:
#   helios_<ver>_linux_<arch>  → binario estático (única pieza: la UI y los
#                                estáticos van embebidos)
#   checksums.txt              → sha256 del binario
#
# Garantías:
#   - descarga a tmp, verifica sha256 ANTES de instalar
#   - backup del binario y del marker anteriores
#   - sustitución atómica del binario (mv sobre el mismo filesystem)
#   - el marker solo se actualiza cuando el servicio responde sano, así que un
#     rollback devuelve binario y versión al mismo estado
#   - nunca instala una versión menor o igual a la instalada
set -eu

usage() {
  cat <<'EOF'
Uso: helios-update.sh [--check]

  --check  dice si hay una release mas nueva, sin descargar ni instalar nada
  -h       esta ayuda
EOF
}

CHECK=0
for arg in "$@"; do
  case "$arg" in
    --check) CHECK=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "opcion desconocida: $arg" >&2; usage >&2; exit 2 ;;
  esac
done

APP=helios
REPO=gnacho/helios
ARCH="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
# El layout sale del entorno para que el mismo script sirva a una instalación
# (/opt/helios, helios-go) y a un hub (/opt/helios-hub, helios-hub). Sin
# variables, las rutas de siempre.
OPT_DIR="${HELIOS_OPT_DIR:-/opt/helios}"
STATE_DIR="$OPT_DIR/data"
MARKER="$OPT_DIR/.release-id"
ENV_FILE="${HELIOS_ENV_FILE:-$OPT_DIR/server/.env}"
BIN="$OPT_DIR/server/helios-go"
SERVICE_NAME="${HELIOS_SERVICE:-helios-go}"
# El progreso lo escribe root, así que vive fuera del directorio de datos del
# servicio: si estuviera dentro, un usuario del servicio podría plantar un
# symlink y hacer que root escribiera en otra ruta.
PROGRESS_DIR="$OPT_DIR/.update-state"
PROGRESS_FILE="$PROGRESS_DIR/update-progress.json"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

# Binario y backups pertenecen a root: el servicio solo necesita leer y ejecutar.
# Si el usuario del servicio pudiera escribir el binario o un backup, un fallo
# en Helios se convertiria en ejecucion arbitraria como root en el siguiente
# arranque o en un rollback.
ROOT_OWNED_MODE=0755
BACKUP_MODE=0700
RESTART_DELAY=60

# Límites de red: ninguna descarga debe poder colgar el updater (TimeoutStartSec=600).
# Transporte fijo a HTTPS con pocos redirects: una redirección a http:// o a otro
# host no puede degradar la descarga silenciosamente.
CURL_NET="--proto =https --proto-redir =https --max-redirs 3"
API_MAX_TIME=30
API_MAX_BYTES=1048576
DOWNLOAD_MAX_TIME=120
DOWNLOAD_MAX_BYTES=268435456
CHECKSUMS_MAX_BYTES=65536

log() { logger -t "$APP-update" "$@"; }

progress() {
  _line="$(printf '{"step":"%s","pct":%d,"ts":%d}' "$1" "$2" "$(date +%s)")"
  mkdir -p -m 0755 "$PROGRESS_DIR"
  # Escape de symlink: si el destino ya es un enlace o no es regular, se
  # descarta antes de escribir. El temporal nace con O_EXCL por el nombre
  # aleatorio y se instala con mv atómico en el mismo sistema de archivos.
  if [ -L "$PROGRESS_FILE" ] || { [ -e "$PROGRESS_FILE" ] && [ ! -f "$PROGRESS_FILE" ]; }; then
    rm -f -- "$PROGRESS_FILE"
  fi
  _tmp="$(mktemp "$PROGRESS_DIR/.progress.XXXXXX")"
  printf '%s\n' "$_line" > "$_tmp"
  chmod 0644 "$_tmp"
  mv -f -- "$_tmp" "$PROGRESS_FILE"
  # El servidor lee el progreso desde el directorio de datos. El enlace vive
  # en el directorio escribible por el servicio y apunta al fichero root-owned,
  # nunca al revés, así que un symlink plantado no redirige la escritura.
  mkdir -p -m 0755 "$STATE_DIR"
  if [ -L "$STATE_DIR/update-progress.json" ] || [ -e "$STATE_DIR/update-progress.json" ]; then
    rm -f -- "$STATE_DIR/update-progress.json"
  fi
  ln -sfn "$PROGRESS_FILE" "$STATE_DIR/update-progress.json"
  echo "STEP:$1"
}

# Compara dos versiones X.Y.Z. Devuelve 0 cuando la primera es estrictamente
# mayor que la segunda. Cadenas no numéricas se consideran no comparables.
ver_is_newer() {
  _new="$1"
  _old="$2"
  [ -n "$_new" ] && [ -n "$_old" ] || return 1
  _on="$(printf '%s' "$_old" | tr -d 'v')"
  _nn="$(printf '%s' "$_new" | tr -d 'v')"
  _a="$(printf '%s' "$_nn" | cut -d. -f1)"
  _b="$(printf '%s' "$_nn" | cut -d. -f2)"
  _c="$(printf '%s' "$_nn" | cut -d. -f3)"
  _x="$(printf '%s' "$_on" | cut -d. -f1)"
  _y="$(printf '%s' "$_on" | cut -d. -f2)"
  _z="$(printf '%s' "$_on" | cut -d. -f3)"
  for _part in "$_a" "$_b" "$_c" "$_x" "$_y" "$_z"; do
    case "$_part" in
      ''|*[!0-9]*) return 1 ;;
    esac
  done
  _a=${_a:-0}; _b=${_b:-0}; _c=${_c:-0}
  _x=${_x:-0}; _y=${_y:-0}; _z=${_z:-0}
  if [ "$_a" -ne "$_x" ]; then [ "$_a" -gt "$_x" ]; return $?; fi
  if [ "$_b" -ne "$_y" ]; then [ "$_b" -gt "$_y" ]; return $?; fi
  [ "$_c" -gt "$_z" ]
}

# El health check no puede asumir el puerto 80: Helios escucha en PORT y detrás
# de un proxy el puerto publicado puede ser otro.
# Usuario y grupo con los que systemd arranca el servicio. Sin ellos no se puede
# saber si el binario que se acaba de instalar es siquiera ejecutable: un
# chmod/chown pensado para root deja al servicio sin acceso a su propio
# WorkingDirectory y systemd falla con 200/CHDIR antes de ejecutar nada.
svc_user() {
  _u="$(systemctl show "$SERVICE_NAME" -p User --value 2>/dev/null || true)"
  printf '%s' "${_u:-root}"
}

svc_group() {
  _g="$(systemctl show "$SERVICE_NAME" -p Group --value 2>/dev/null || true)"
  if [ -z "$_g" ]; then _g="$(svc_user)"; fi
  printf '%s' "$_g"
}

# El directorio del binario no puede ser escribible por el servicio (plantaria
# un binario que systemd ejecutaria), pero SI tiene que poder atravesarlo y
# ejecutar lo que hay dentro. 0750 solo cumple eso cuando el grupo es el del
# servicio, asi que el grupo se fija explicitamente en vez de darlo por hecho.
ensure_bin_access() {
  _user="$(svc_user)"
  _group="$(svc_group)"
  [ "$_user" = "root" ] && return 0
  if [ -d "$OPT_DIR/server" ]; then
    chown "root:$_group" "$OPT_DIR/server" 2>/dev/null || true
    chmod 0750 "$OPT_DIR/server"
  fi
  if [ -f "$BIN" ]; then
    chown "root:$_group" "$BIN" 2>/dev/null || true
    chmod "$ROOT_OWNED_MODE" "$BIN"
  fi
  if [ -f "$MARKER" ]; then
    chmod 0644 "$MARKER"
  fi
}

# Comprueba, como el usuario del servicio, que puede entrar en el directorio y
# ejecutar el binario. Devuelve 1 si no, para poder abortar antes de reiniciar.
check_bin_access() {
  _user="$(svc_user)"
  [ "$_user" = "root" ] && return 0
  _runner=""
  if command -v runuser >/dev/null 2>&1; then
    _runner="runuser -u $_user --"
  elif command -v setpriv >/dev/null 2>&1 && command -v id >/dev/null 2>&1; then
    _runner="setpriv --reuid=$_user --regid=$(id -g "$_user" 2>/dev/null || echo "$_user") --clear-groups --"
  else
    return 0
  fi
  $_runner sh -c "cd '$OPT_DIR/server' && test -x '$BIN'" >/dev/null 2>&1 || return 1
  return 0
}

health_port() {
  _port=""
  if [ -r "$ENV_FILE" ]; then
    _port="$(sed -n 's/^[[:space:]]*PORT[[:space:]]*=[[:space:]]*//p' "$ENV_FILE" | tail -n1 | tr -d '"'"'"'[:space:]')"
  fi
  case "$_port" in
    ''|*[!0-9]*) _port=${PORT:-8080} ;;
  esac
  printf '%s' "$_port"
}

# Autoactualizar: una pasada del timer no aplica nada si el administrador lo
# ha desactivado en la app (fichero .auto-update-off en el directorio de
# datos). Una petición hecha desde la app (.update-requested) sí se aplica.
# Sin fichero, activado: así siguen las instalaciones que ya existían.
REQUESTED=0
[ -e "$STATE_DIR/.update-requested" ] && REQUESTED=1
if [ "$CHECK" = "0" ] && [ "$REQUESTED" = "0" ] && [ -e "$STATE_DIR/.auto-update-off" ]; then
  log "autoactualizar desactivado: no se aplica nada"
  echo "autoactualizar desactivado"
  exit 0
fi

rm -f "$STATE_DIR/.update-requested" 2>/dev/null || true

# The version is resolved through the web redirect (/releases/latest answers 302
# towards /releases/tag/vX.Y.Z), which costs no API quota. Read the status code
# and the Location without downloading the destination page.
_latest_resp="$(curl -sS $CURL_NET --max-time "$API_MAX_TIME" --max-filesize "$API_MAX_BYTES" \
  -o /dev/null -w '%{http_code} %{redirect_url}' \
  "https://github.com/$REPO/releases/latest" || true)"
VER="$(printf '%s' "$_latest_resp" | sed -n 's#.*/releases/tag/\(v\?[0-9][^ ]*\).*#\1#p')"
if [ -z "$VER" ]; then
  log "no se pudo resolver release latest"
  [ "$CHECK" = "1" ] || progress "error" 0
  case "$_latest_resp" in
    403*|429*)
      echo "error: limite de peticiones de GitHub alcanzado, intentalo mas tarde" >&2 ;;
    *)
      echo "error: no se pudo consultar la ultima release" >&2 ;;
  esac
  exit 4
fi
VER_NO_V="$(printf '%s' "$VER" | sed 's/^v//')"
CURRENT="$(cat "$MARKER" 2>/dev/null || true)"

# --check: solo informa, no toca el estado del actualizador.
if [ "$CHECK" = "1" ]; then
  if [ -z "$CURRENT" ]; then
    echo "instalada: desconocida · disponible: $VER_NO_V"
  elif [ "$CURRENT" = "$VER_NO_V" ]; then
    echo "al dia: $CURRENT"
  else
    echo "disponible: $VER_NO_V (instalada: $CURRENT)"
  fi
  exit 0
fi

progress "fetch" 5

if [ -n "$CURRENT" ] && [ "$CURRENT" = "$VER_NO_V" ]; then
  log "al día ($VER_NO_V)"; rm -f "$PROGRESS_FILE"; exit 0
fi

# Nunca degradar: una release latest anterior a la instalada es un error, no una actualización.
if [ -n "$CURRENT" ] && ! ver_is_newer "$VER_NO_V" "$CURRENT"; then
  log "release $VER_NO_V no es mas nueva que la instalada $CURRENT: se ignora"
  progress "error" 0
  echo "error: la release disponible ($VER_NO_V) no es mas nueva que la instalada ($CURRENT)" >&2
  exit 7
fi

progress "download" 15
BIN_NAME="helios_${VER_NO_V}_linux_${ARCH}"
BASE="https://github.com/$REPO/releases/download/$VER"
curl -fsSL $CURL_NET --max-time "$DOWNLOAD_MAX_TIME" --max-filesize "$DOWNLOAD_MAX_BYTES" \
  "$BASE/$BIN_NAME" -o "$TMP_DIR/helios-go"
progress "download" 55
TS="$(date +%s)"
curl -fsSL $CURL_NET --max-time "$DOWNLOAD_MAX_TIME" --max-filesize "$CHECKSUMS_MAX_BYTES" \
  "$BASE/checksums.txt?nc=$TS" -o "$TMP_DIR/checksums.txt"

progress "verify" 60
EXPECTED_BIN="$(awk -v f="$BIN_NAME" '$0 ~ f {print $1; exit}' "$TMP_DIR/checksums.txt")"
[ -n "$EXPECTED_BIN" ] || { log "checksums.txt sin entrada para $BIN_NAME"; progress "error" 0; exit 5; }
GOT_BIN="$(sha256sum "$TMP_DIR/helios-go" | awk '{print $1}')"
[ "$EXPECTED_BIN" = "$GOT_BIN" ] || { log "SHA256 binario NO coincide"; progress "error" 0; exit 5; }
progress "verify" 70

progress "install" 72
TS="$(date +%Y%m%d-%H%M%S)"
BACKUP_BIN="$OPT_DIR/server/helios-go.bak-$TS"
BACKUP_MARKER=""
if [ -f "$MARKER" ]; then
  BACKUP_MARKER="$OPT_DIR/.release-id.bak-$TS"
  cp -a "$MARKER" "$BACKUP_MARKER"
  chmod 0600 "$BACKUP_MARKER"
fi
if [ -f "$BIN" ]; then
  cp -a "$BIN" "$BACKUP_BIN"
  chmod "$BACKUP_MODE" "$BACKUP_BIN"
fi

# Binario: copia al lado con propietario root y mv atómico. El usuario del
# servicio nunca puede escribir el binario que se ejecuta ni los backups.
install -m "$ROOT_OWNED_MODE" -o root -g root "$TMP_DIR/helios-go" "$OPT_DIR/server/helios-go.new"

progress "install" 88
mv -f "$OPT_DIR/server/helios-go.new" "$BIN"
chown root:root "$BIN"
chmod "$ROOT_OWNED_MODE" "$BIN"
# El directorio del binario queda escribible solo por root, pero atravesable y
# ejecutable por el usuario del servicio.
ensure_bin_access

# Si el servicio no puede ni entrar en su WorkingDirectory, reiniciar solo sirve
# para tumbarlo: se vuelve atras aqui, con el binario viejo todavia intacto.
if ! check_bin_access; then
  log "el usuario del servicio no puede ejecutar el binario instalado: ROLLBACK sin reiniciar"
  if [ -f "$BACKUP_BIN" ]; then
    mv -f "$BACKUP_BIN" "$BIN"
    ensure_bin_access
  fi
  progress "error" 0
  exit 6
fi

progress "restart" 92

if [ "${SKIP_RESTART:-0}" != "1" ]; then
  systemctl restart "$SERVICE_NAME"
  # Espera a que arranque y responde con el nuevo binario antes de declarar la versión.
  HPORT="$(health_port)"
  OK=0
  i=0
  while [ $i -lt 15 ]; do
    sleep 1
    if curl -fsS --max-time 3 "http://127.0.0.1:$HPORT/health" >/dev/null 2>&1; then OK=1; break; fi
    i=$((i+1))
  done
  if [ "$OK" != "1" ]; then
    log "el servicio no respondió tras actualizar: ROLLBACK a la versión anterior"
    if [ -f "$BACKUP_BIN" ]; then
      mv -f "$BACKUP_BIN" "$BIN"
      if [ -n "$BACKUP_MARKER" ] && [ -f "$BACKUP_MARKER" ]; then
        mv -f "$BACKUP_MARKER" "$MARKER"
      else
        rm -f "$MARKER"
      fi
      # Los backups se guardan en 0700/0600 para que el servicio no pueda
      # tocarlos; al volver a ser el binario y el marcador vivos tienen que
      # recuperar sus modos, o el rollback deja el servicio sin poder arrancar.
      ensure_bin_access
      systemctl restart "$SERVICE_NAME" || true
      # Un rollback que no levanta el servicio es peor que la actualizacion
      # fallida: se dice en el log, porque nadie mas lo va a mirar.
      sleep 3
      if ! systemctl is-active --quiet "$SERVICE_NAME"; then
        log "ATENCION: el rollback no ha conseguido levantar el servicio, revisar a mano"
      fi
    fi
    progress "error" 0
    exit 6
  fi
fi

# La versión instalada solo se declara cuando el servicio ya está sano.
printf '%s' "$VER_NO_V" > "$MARKER"
chmod 0644 "$MARKER"
chown "root:$(svc_group)" "$MARKER" 2>/dev/null || true
[ -n "$BACKUP_MARKER" ] && rm -f "$BACKUP_MARKER"

log "actualizado a $VER_NO_V"
progress "done" 100
