#!/bin/sh
# Extrae del CHANGELOG.md la sección de una versión, para usarla como cuerpo de
# la release de GitHub.
#
# El cuerpo de la release no es decorativo: la pantalla de ajustes lo descarga y
# se lo enseña al usuario antes de que pulse "actualizar" (ver releaseBody en
# internal/update/update.go). Hasta ahora el workflow subía los binarios y nunca
# ponía cuerpo, así que ese recuadro salía vacío en todas las versiones (#366).
#
# Sale con error si no encuentra la sección: una release sin notas es un fallo
# del corte de versión, no algo que deba pasar en silencio.
#
# Uso: changelog-section.sh <version|vVersion> [ruta-al-CHANGELOG]
set -eu

VER="${1:-}"
CHANGELOG="${2:-$(dirname "$0")/../CHANGELOG.md}"

if [ -z "$VER" ]; then
  echo "uso: $0 <version> [CHANGELOG.md]" >&2
  exit 2
fi

# Acepta tanto v1.11.0 como 1.11.0: el tag lleva la v, el encabezado no.
VER="${VER#v}"

if [ ! -f "$CHANGELOG" ]; then
  echo "error: no existe $CHANGELOG" >&2
  exit 2
fi

# El encabezado de la versión abre la sección y el siguiente "## " la cierra.
# Se omite el propio encabezado porque la página de la release ya lleva el tag
# como título, y se recortan las líneas en blanco de los extremos.
SECTION="$(awk -v ver="$VER" '
  $0 ~ "^## \\[" ver "\\]" { found = 1; next }
  found && /^## / { exit }
  found { print }
' "$CHANGELOG")"

# Quita líneas en blanco al principio y al final sin tocar las de en medio.
SECTION="$(printf '%s\n' "$SECTION" | sed -e '/./,$!d' | sed -e ':a' -e '/^\s*$/{$d;N;ba' -e '}')"

if [ -z "$SECTION" ]; then
  echo "error: no hay sección para la version $VER en $CHANGELOG" >&2
  exit 1
fi

printf '%s\n' "$SECTION"
