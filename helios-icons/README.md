# Iconos de marca de Helios

Sol con rayo en trazo redondeado (doce destellos en los iconos de app, ocho en
el favicon transparente). El set incluye la versión transparente para la
pestaña y las baldosas redondeadas clara y oscura para instalar la app.

| Fichero | Uso |
|---|---|
| `favicon.svg` | favicon transparente (`assets/root/favicon.svg` y `landing/favicon.svg`) |
| `helios-icon-light.svg`, `helios-icon-dark.svg` | iconos de app con baldosa clara / oscura |
| `helios-maskable.svg`, `helios-maskable-light.svg` | versiones a sangre para recortes maskable |
| `claro/`, `oscuro/` | PNG 16/32/180/192/512 y `favicon.ico` de cada baldosa |
| `pwa-maskable-512.png` | icono maskable 512 ya rasterizado |

Mapa en la app embebida (`server-go/internal/web/assets/root/`): `favicon.svg`
es el transparente; `favicon-32.png` sale de `claro/helios-icon-32.png`; PWA
(`pwa-icon-192/512.png`) y `apple-touch-icon.png` salen de `oscuro/`. La landing
lleva los mismos `favicon.svg`, `favicon-32.png`, `favicon-192.png`,
`favicon-512.png` y `apple-touch-icon.png`. `preview-set.png` es la hoja de
muestra.

Regenerar los PNG de una baldosa desde su SVG (rsvg-convert):

```bash
for sz in 16 32 180 192 512; do
  rsvg-convert -w $sz -h $sz helios-icon-light.svg -o claro/helios-icon-$sz.png
  rsvg-convert -w $sz -h $sz helios-icon-dark.svg -o oscuro/helios-icon-$sz.png
done
magick claro/helios-icon-16.png claro/helios-icon-32.png \
  -define icon:auto-resize=32,16 claro/favicon.ico
```
