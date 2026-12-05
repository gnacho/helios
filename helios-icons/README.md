# Iconos de marca de Helios

Sol con rayo recortado dentro, en dos versiones. El mismo dibujo en las dos, lo
único que cambia es el fondo: la clara va sobre el lienzo de la app
(`#F4F6FA`) y la oscura sobre el fondo oscuro (`#080D1A`) con un halo ámbar
detrás del disco.

| Fichero | Uso |
|---|---|
| `claro/helios-icon.svg` | favicon de navegadores con tema claro (`server-go/internal/web/assets/root/favicon.svg` y `landing/favicon.svg`) |
| `oscuro/helios-icon.svg` | favicon con tema oscuro (`server-go/internal/web/assets/root/helios-icon-dark.svg`) |
| `claro/helios-icon-{16,32,180,192,512}.png` | favicon PNG y landing |
| `oscuro/helios-icon-{16,32,180,192,512}.png` | PWA (`pwa-icon-192/512`) e icono de iOS (`apple-touch-icon`) |
| `{claro,oscuro}/favicon.ico` | navegadores antiguos |

Los ficheros que sirve la app se copian a
`server-go/internal/web/assets/root/` (van embebidos en el binario) y los de la
landing a `landing/`. `preview-set.png` es la hoja de muestra.

Regenerar los PNG desde el SVG (rsvg-convert):

```bash
for sz in 16 32 180 192 512; do
  rsvg-convert -w $sz -h $sz claro/helios-icon.svg -o claro/helios-icon-$sz.png
  rsvg-convert -w $sz -h $sz oscuro/helios-icon.svg -o oscuro/helios-icon-$sz.png
done
magick claro/helios-icon-16.png claro/helios-icon-32.png \
  -define icon:auto-resize=32,16 claro/favicon.ico
```

En las pantallas que enmascaran el icono (Android, PWA `maskable`) el fondo
redondeado se recorta sin perder el sol: el dibujo vive dentro del 80 % central.
