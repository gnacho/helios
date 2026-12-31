# Changelog

Todos los cambios notables de Helios se documentan en este fichero.

El formato se basa en [Keep a Changelog](https://keepachangelog.com/es/1.1.0/),
y este proyecto se adhiere a [Versionado Semántico](https://semver.org/lang/es/).

## [1.15.2] - 2026-12-31

Vuelve el deslizamiento lateral móvil al cambiar de vista.

### Fixed

- **El contenido se desliza de lado en móvil al navegar entre vistas.** Las reglas de animación seguían en la hoja, pero tras la migración del shell de React nadie marcaba la dirección (`data-nav-dir`). Ahora al navegar por el menú el contenido entra y sale deslizándose hacia delante o hacia atrás según el orden de las entradas, y al cruzar entre el Resumen del hub y una instalación la dirección viaja en `sessionStorage` porque el hub envía `Referrer-Policy: no-referrer`. El armazón queda quieto y se respeta la preferencia de reducir movimiento. (#450, #451, #452)

## [1.15.1] - 2026-12-31

El diagrama de flujo del Resumen se mueve en vivo con el resto del panel.

### Fixed

- **El diagrama de flujo se actualiza en caliente.** El porcentaje de batería, su icono de estado, las flechas activas y los valores de fotovoltaica y casa se pintaban una vez en el servidor y se quedaban congelados hasta recargar. Ahora siguen el flujo en vivo por SSE como la tira de valores: la animación de puntos no se reinicia y el tablero del hub sigue estático. La potencia de batería negativa es descarga (positiva, carga), como ya indicaban el texto de estado y las gráficas. (#447, #448)

## [1.15.0] - 2026-12-29

El hub deja el menú lateral en el Resumen y en la gestión (a ancho completo) y
lo mantiene en las instalaciones, con el selector de instalaciones siempre en
la cabecera junto al título y el cambio de vista animado.

### Changed

- **El selector de instalaciones vive en la cabecera, junto al título de la
  página.** Ya no cambia de sitio entre el Resumen y una instalación: en el
  Resumen y en la gestión del hub queda junto a la marca y en las páginas de
  instalación junto al título. (#444)
- **En la barra lateral de una instalación se muestra su nombre en texto
  plano, centrado y más grande, bajo el logo.** Antes había ahí un segundo
  desplegable; en el rail colapsado queda solo el pin con su título. (#444)
- **La barra lateral del hub quita la coletilla "Resumen de instalaciones".**
  El nombre del hub basta como cabecera. (#442)

### Added

- **Cambiar entre instalaciones se hace sin recargar y Resumen <-> instalación
  se funde.** Cambiar de una instalación a otra comparte barra lateral y se
  resuelve con un parche Datastar que deja el marco quieto; cruzar entre el
  Resumen (ancho completo) y una instalación recarga con view transition
  cross-document en navegadores compatibles y con un fundido del contenido en
  Firefox. Todo respeta la preferencia de reducir movimiento. (#444)

## [1.14.1] - 2026-12-29

La serie diaria respeta la unidad automática de la batería y la app toma la
zona horaria de Home Assistant, así que los días y sus etiquetas cuadran
aunque el host o el contenedor corran en UTC.

### Fixed

- **La serie diaria usa la unidad automática de la batería.** Con el sensor de
  potencia en vatios y sin unidad configurada, la serie guardaba el valor en
  vatios como si fueran kW (por ejemplo 500 en vez de 0,5 kW) y el balance
  derivado salía mal. Ahora usa la misma unidad automática que el cálculo en
  vivo, también en producción y pinzas. (#425, #439)
- **Los días siguen la zona horaria de Home Assistant.** Al arrancar se lee
  `time_zone` de `/api/config` y se usa para las claves de día, las ventanas
  de backfill y las etiquetas de las series; antes un host o contenedor en UTC
  etiquetaba todo una hora antes (dos en verano). Si `TZ` está definido en el
  entorno manda ese valor; si Home Assistant no responde se queda la zona del
  host con un aviso en el log. (#426, #440)

## [1.14.0] - 2026-12-29

El cargador se puede gobernar con un selector de Home Assistant, el tablero
y las páginas del hub se mantienen al día solos y el inicio de sesión deja
ver la contraseña y bloquea de verdad tras cinco fallos. El icono de Helios
estrena el sol con rayo en la app, el hub y la web.

### Added

- **Selector de Home Assistant como interruptor del cargador.** El campo
  del interruptor en Ajustes > Cargador acepta también una entidad `select`.
  Los campos opcionales de opción encendida y apagada indican qué valor
  significa encendido (por ejemplo `Cargar` y `Parar`). La página del
  cargador, los controles del hub y los ajustes de la instalación desde el
  hub usan esas opciones para mandar el comando y para leer si está en
  marcha. (#428, #429)
- **El tablero del hub se refresca solo.** La página Resumen del hub repinta
  cada 30 segundos sus cifras, estados, flujos y curvas del día sin recargar
  y sin martillear a las instalaciones. Antes se quedaba congelada con lo que
  había al abrirla. (#436, #437)
- **Ver la contraseña al iniciar sesión.** Un botón de ojo dentro del campo
  alterna entre contraseña oculta y visible. (#432, #433)
- **Credenciales de la demo en el login.** En la demo pública, la pantalla de
  inicio de sesión muestra el usuario y la contraseña de la cuenta
  compartida. (#415, #416)

### Changed

- **Icono nuevo de Helios.** Un sol con rayo sustituye al anterior en el
  login, la cabecera, la pestaña, los iconos de app instalada (PWA e iOS), el
  hub y la landing. El service worker cambia de caché para que las apps
  instaladas descarguen el icono nuevo. (#430, #431)
- **Dependencias actualizadas.** templ 0.3.1118, golang.org/x/crypto 0.62.0,
  golang.org/x/image y modernc.org/sqlite en el servidor; TypeScript 7.1.2
  en la landing. (#421, #422)

### Fixed

- **Los campos de acceso no se borran si la contraseña falla.** Un intento
  fallido vuelve a pintar el login con el usuario y la contraseña escritos
  tal cual y el error visible; también en el aviso de bloqueo y en la ruta
  antigua `/login?err=1`. (#432, #433)
- **Cargador del hub en el móvil: deslizar entre cargadores.** La página del
  cargador del hub pinta todos los paneles del sitio y permite arrastrar
  entre ellos, también después de cambiar de pestaña o de periodo. Con un
  solo cargador la página ya no desborda en horizontal ni pierde el menú.
  (#434, #435)
- **La demo pública simula sus gráficas de día completo.** El mock de la demo
  calcula cada día de forma coherente, con los contadores de vida y la
  potencia de batería como magnitud, y añade sensores de detalle de batería.
  (#413, #414, #417, #418)

### Security

- **El bloqueo tras cinco fallos dura cinco minutos completos.** El quinto
  fallo fijaba el bloqueo al final de la ventana de conteo, así que cinco
  fallos rápidos cerca del final podían bloquear casi nada. Ahora el bloqueo
  empieza a contar desde el quinto fallo. (#432, #433)

## [1.13.3] - 2026-12-25

La autonomía de la batería ya no cuenta la energía que queda por debajo de
la reserva, y la página de la batería puede enseñar su tensión.

### Fixed

- **La autonomía estimada descuenta la reserva.** Se calculaba con toda la
  energía almacenada, también la que hay por debajo de la reserva del 20 %,
  que el inversor no entrega. Con la batería en reposo al 14 % se anunciaban
  horas de autonomía. Ahora solo cuenta lo que hay por encima de la reserva,
  y si no queda nada la tarjeta no aparece.

### Added

- **Tensión de la batería.** En Ajustes > Editar topología hay un campo
  opcional para el sensor de tensión. Si lo rellenas, la página de la
  batería muestra la tensión junto a lo cargado y descargado del día. Sirve,
  por ejemplo, para confirmar cómo están conectados los módulos: un banco de
  48 V marca entre 51 y 55 V.

## [1.13.2] - 2026-12-25

Las instalaciones con un inversor que no es el de la instalación de
referencia ya no heredan sus placas ni sus kWp, los recuadros de Ajustes
recuperan el color y el icono es el nuevo.

### Fixed

- **Placas y kWp propios en cada instalación.** Si un inversor se guardaba
  sin kWp, la app rellenaba los huecos con el inversor de la instalación de
  referencia que ocupaba la misma posición: salían 4,4 kWp y 10 placas de
  440 W, y el rendimiento por kWp se calculaba con ese dato. También podía
  heredar su tope diario de producción, sus correcciones de energía y su
  sensor de estado. Ahora cada inversor solo toma de la base lo que es suyo:
  sin kWp configurados, Ajustes muestra 0 en vez de un dato ajeno.
  Revisa la potencia de tus placas en Ajustes > Editar topología.
- **Placas de dos tipos.** El campo de placas acepta varios grupos:
  "14 × 450 W + 10 × 550 W" cuenta 24 placas.
- **Los recuadros de "Tu instalación" ya no salen con borde negro.** Cada
  inversor lleva el color que tiene en las gráficas y el total, verde. El
  color de un inversor que no es Solis ni Fox pasa de verde a azul, para no
  confundirse con el autoconsumo.
- **El icono nuevo en todas partes.** Pestaña, iPhone, app instalada y web.
  Con el tema oscuro ya no aparece sobre fondo negro. La app instalada
  descarga el icono nuevo en vez de seguir con el guardado.
- La entrada del menú que eliges llega desde el lado de la que dejas, igual
  que la barra de color.

## [1.13.1] - 2026-12-25

Versión de seguridad: plegar el menú o cambiar el tema podía devolver el
contenido de una página a quien no tenía sesión. Además, varios retoques del
hub.

### Security

- **Plegar el menú y cambiar el tema ya no enseñan nada sin sesión.** Esas dos
  acciones repintan la página en la que estás, y el repintado no comprobaba la
  sesión: una petición sin iniciar sesión recibía el contenido de la página
  pedida. Afectaba a cualquier instalación y a cualquier hub desde la 1.1.0.
  Ahora, sin sesión, se guarda la preferencia y no se devuelve nada. Con
  sesión, el repintado ya lleva al usuario, así que el nombre del chip y las
  entradas de administrador no desaparecen al plegar el menú. Recomendamos
  actualizar.

### Changed

- **Ajustes vuelve abajo, junto a plegar menú.** En una instalación del hub,
  los ajustes de la instalación salen de la lista y vuelven al pie del menú,
  como en una instalación normal. En móvil siguen en la barra inferior.
- **El menú lateral mide lo que sus etiquetas.** Ya no ocupa 232 px fijos: se
  ajusta al idioma (unos 170 px en castellano) con el mismo margen a cada
  lado, y el lema del logo pasa a dos líneas en vez de ensancharlo.
- **"Resumen" en vez de "Resumen global".** En el selector de instalaciones y
  en el tablero del hub. El selector mide ahora lo que el nombre más largo.
- **La barra de color del menú se desliza** desde la entrada que dejas hasta
  la nueva.
- El chip de usuario tiene un estado al pasar el ratón más visible.

### Fixed

- El selector de instalaciones se abría por debajo de la barra de pestañas
  del cargador.

## [1.13.0] - 2026-12-25

Cada instalación se configura entera desde el hub, el cargador del hub hace
lo mismo que el de casa y las direcciones de la app pasan a inglés.

### Added

- **Ajustes de la instalación desde el hub.** Dentro de una instalación, un
  administrador del hub tiene una entrada "Ajustes" en el menú con las mismas
  secciones que la propia instalación: datos y ubicación, sensores,
  extensiones, precios, actualización automática y hora del resumen. El
  nombre es el mismo en los dos sitios: al cambiarlo desde el hub se guarda en
  la instalación y en el hub. La instalación necesita esta versión y un token
  con permiso de escritura de un administrador. Si le falta algo, la página
  dice qué. Desde el hub no se toca la conexión con Home Assistant ni se
  aplican actualizaciones.
- **El cargador del hub, igual que el local.** Cambia de pestaña y de periodo
  sin recargar la página, refresca la curva del día cada minuto y deja subir
  la foto del cargador.
- **Resumen global con tarjetas.** La tarjeta de totales del hub se llama
  ahora "Resumen global" y enseña la potencia del momento, la producción con
  su autoconsumo, el consumo con su autosuficiencia, la red con el vertido,
  los totales de 7 y 30 días y una barra con lo que ha producido hoy cada
  instalación. Autoconsumo y autosuficiencia se ponderan con las cifras de
  cada instalación.

### Changed

- **El menú del usuario del hub solo abre Ajustes.** Instalaciones y cerrar
  sesión están dentro de Ajustes, y la sección Instalaciones solo la ven los
  administradores.
- **El idioma por defecto es el inglés.** Afecta a las instalaciones nuevas y
  a los usuarios sin idioma elegido. Los usuarios que ya existen conservan el
  suyo. Para cambiar el idioma por defecto existe la variable
  `HELIOS_DEFAULT_LANG` (`en`, `es` o `zh-CN`).
- **Las direcciones de las páginas están en inglés:** `/battery`, `/history`,
  `/inverters`, `/charger`, `/car` y `/settings`, también dentro del hub. Las
  antiguas en castellano redirigen a las nuevas, así que los marcadores, la
  app instalada y los enlaces de las notificaciones siguen funcionando.

## [1.12.0] - 2026-12-25

El hub deja de ser una página metida en el panel de una instalación y pasa a
tener su propio marco, desde el que también se maneja el cargador de cada
casa. Y la app aprende a actualizarse sola una vez por semana.

### Added

- **El hub ocupa toda la pantalla.** Fuera de una instalación ya no hay menú
  lateral: arriba quedan el logo, el desplegable de instalaciones (con
  "Resumen global" el primero), las alertas y el menú del usuario, que lleva
  Instalaciones, los ajustes del hub y cerrar sesión. Dentro de una
  instalación el menú lateral ya no repite las entradas del hub.
- **Tarjetas del tablero más compactas.** Una sola línea de cabecera, las
  cuatro cifras en fila y el flujo de energía en vivo junto a la gráfica del
  día, que gana anchura y pierde altura.
- **Actualizar automáticamente.** Nuevo interruptor en Ajustes >
  Administración, activado por defecto. Comprueba los domingos a las 3:00 y,
  si el equipo estaba apagado a esa hora, lo hace al arrancar. Con el
  interruptor apagado la app sigue avisando de las versiones nuevas y el botón
  de aplicar sigue funcionando. El mismo script sirve ahora para el hub, con
  sus propias units (`helios-hub-update.*`).
- **El cargador se maneja desde el hub.** Un administrador del hub ve en la
  página del cargador de cada instalación el botón de encendido, los amperios
  y la programación, igual que en el panel local. Hace falta que la
  instalación tenga esta versión y que el token que el hub guarda de ella
  tenga permiso de escritura y sea de un administrador. Si falta algo, la
  página sigue en solo lectura o explica qué falla.

### Fixed

- **El menú lateral plegado se quedaba en blanco** hasta recargar la página.
  El fundido que esconde las etiquetas mientras el menú se pliega no se
  retiraba nunca después del primer uso.
- **Los totales de 7 y 30 días del tablero salían siempre con guion**, aunque
  las instalaciones tuvieran datos de esos días.
- **La pantalla de novedades salía vacía.** Las releases se publicaban sin
  texto, así que el recuadro que cuenta qué trae una versión antes de
  instalarla estaba siempre en blanco. Ahora cada release lleva su sección de
  este changelog.
- **Un balance de energía incompleto se guardaba como consumo medido.** Al
  reconstruir el histórico, un día con algún término configurado (red,
  batería) sin lectura daba consumo igual a producción. Ahora ese día se queda
  sin consumo derivado y, si hay contadores de consumo, mandan ellos.

## [1.11.0] - 2026-12-23

Una versión entera dedicada a lo mismo: **la app rellenaba los huecos con el
número más halagador o más alarmante en vez de decir "no lo sé"**, y lo que sí
sabía lo escribía con colores que no se leen. Las dos familias se cazaron
midiendo contra las instalaciones reales, no contra la demo.

### Added

- **La batería dice sus ciclos, su salud y su temperatura de verdad.** Antes la
  página estimaba esos tres datos a partir de la carga acumulada y de la edad
  del equipo, y los pintaba con el mismo aspecto que una medición. Ahora se leen
  del propio BMS cuando la instalación los publica, y cuando no los publica la
  tarjeta lo dice en vez de calcular un número plausible.

### Fixed

- **Un total de periodo se anunciaba como la cifra del periodo.** La suma
  preguntaba "¿hay al menos un día con lectura?" y luego imprimía su resultado
  como el del año entero. En la instalación de casa eso era un 2024 enseñando
  "Consumo 0,0 kWh · Autoconsumo 100 % · Ahorro 0,00 €" construido con 1 día de
  352, y un 2025 enseñando "768 kWh" construido con 135 de 365. Ahora las sumas
  conservan su cifra y dicen lo que cubren ("135 de 365 días con lectura"),
  incluidas las que salen en guion, porque esa línea es justo la razón del
  guion. Los periodos completos no llevan salvedad ninguna.
- **Un denominador que falta se leía como un resultado perfecto.** El
  autoconsumo es una media ponderada por producción, así que un día que produjo
  sin lectura de vertido es producción que la media nunca vio: de ahí el
  "Autoconsumo 100 %" de un año con un solo día aprovechable. Ahora el
  porcentaje se publica cuando los días que se quedan fuera pesan menos del 5 %
  de la producción del periodo. Medido en la base real, eso deja fuera el 99,89
  % de la producción de 2024 y el 50,63 % de 2025, y dentro el 0,15 % de 2026,
  que conserva su cifra.
- **El ahorro cobraba como gratis un día que no sabía lo que había comprado.**
  Sumaba las columnas y restaba después, así que un día con consumo pero sin
  lectura de importación se restaba contra un cero. Ahora los euros se acumulan
  día a día sobre los días que tienen las tres columnas, y se acotan día a día:
  un día que importó más de lo que consumió no ahorró nada, y no lo compensa el
  excedente de otro.
- **El CO₂ evitado nunca preguntaba.** Es la producción por un factor y era la
  única tarjeta derivada sin comprobación, de modo que un periodo sin producción
  imprimía "0 kg" y "≈ 0 árboles plantados" como si lo hubiera medido.
- **Se comparaban periodos que no se pueden comparar.** "20 % vs año anterior"
  entre un año leído 135 días y otro leído 1 es un porcentaje sobre nada, y es
  lo más citable de la tarjeta. Ahora el chip exige los dos periodos completos
  en esa métrica.
- **Los ceros que ya estaban escritos en disco.** Las versiones anteriores
  guardaban un cero cuando no había contador, y eso no se arregla dejando de
  escribirlos. Al arrancar, Helios reconstruye cada día desde Home Assistant y,
  solo en los días cuya reconstrucción reproduce la producción que ya estaba
  guardada, convierte en "sin dato" los ceros que ninguna estadística respalda.
  Nunca reescribe una medición, y los días que no puede verificar los deja
  intactos. En la base de casa: 1066 días comparados, 597 corregidos, 581 huecos
  de consumo declarados como tales y los ceros de 2024 reducidos de 352 a 1.
- **La paleta de las gráficas se usaba como letra.** Los colores de serie están
  pensados para un trazo de 3 px y llevaban palabras y cifras de 11 px sin que
  nadie los midiera para eso: el dato instantáneo de cada inversor salía a 2,77
  de contraste, los kWh vertidos a 2,43 y el enlace a la comparativa a 1,97.
  Cada serie tiene ahora su tinta, el mismo matiz y el mismo croma pero oscura
  lo justo para leerse, y los tonos de Tailwind sobre su propia píldora han
  subido de tono. Medido en las siete páginas y los dos temas: de 104 fallos AA
  en la primera pasada a 0.
- **El blanco sobre el ámbar de la marca medía 1,67.** El degradado de marca
  llevaba texto blanco, que es el peor par posible sobre ese ámbar. La tinta
  legible sobre la marca es ahora un token propio, igual en los dos temas.
- **El tercer nivel de texto no se leía en ningún tema.** La jerarquía tenía
  tres tonos de gris y el más tenue fallaba AA tanto en claro como en oscuro.
  Ahora hay dos niveles de color en ambos temas y la tercera distinción es
  tipográfica, no de contraste.
- **Los inversores salían "Online" sin una sola lectura**, y el dial de carga y
  la tarjeta de batería daban por vacía una batería de la que no sabían nada.
- **Con Home Assistant caído, el panel decía estar en directo.** Además, la
  reconexión contaba nanosegundos donde debía contar segundos, así que un HA
  muerto se convertía en un bucle apretado.
- **El hub contaba de menos todas las semanas**, porque las ventanas del
  contrato terminaban hoy en vez de incluir el día en curso.
- **La página del cargador se caía sin Home Assistant** en vez de degradar, y la
  página de "no encontrado" imprimía el pie dos veces.
- **El estado vacío del histórico se inventaba una fecha de inicio** y llamaba
  futuro al pasado.
- **El actualizador gastaba cuota de la API de GitHub** para resolver una
  etiqueta de versión que podía resolver sin ella.

### Changed

- Los tres catálogos de traducción (es, en, zh-CN) se comprueban unos contra
  otros en cada build: una clave que exista en uno y falte en otro rompe el
  gate, en vez de aparecer en pantalla como el nombre de la clave.
- Dos tests del flujo de actualización medían el reloj en vez de esperar al
  evento, así que fallaban cuando la máquina estaba ocupada. Ahora esperan a la
  condición, y de paso tardan 0,67 s en vez de 5,36 s.

## [1.10.0] - 2026-12-22

### Added

- **El hub enseña cada instalación entera, sin cambiar de ventana.** Hasta
  ahora, el hub resumía las instalaciones en tarjetas y para ver el detalle de
  una había que abrir su panel aparte, volver a identificarse y perder el hilo.
  Ahora cada instalación tiene dentro del hub sus propias páginas de hoy,
  batería, histórico, inversores e histórico por inversor, servidas con el
  mismo diseño del panel y leídas con el token de esa instalación. El tablero
  pasa a una instalación por fila, con la gráfica del día de cada una pintada
  con el mismo componente que usa su panel, no con una miniatura distinta.
- **La página del cargador de cada instalación, en solo lectura.** Completa el
  recorrido anterior: desde el hub se ve la carga de hoy, el histórico por
  semana, mes y año, y los totales de cada cargador, con una pestaña por
  cargador cuando la instalación tiene más de uno. El hub **nunca** reenvía una
  orden de encendido ni de amperaje: la página se construye sin un solo control
  de escritura, a propósito, porque un panel que vigila varias casas no es el
  sitio desde el que enchufar un coche a ciegas.
- **La foto del cargador remoto.** La cabecera de esa página enseñaba un nombre
  y un chip de estado en una tarjeta por lo demás vacía. La foto es una lectura
  pura y es lo que dice de un vistazo qué coche se está mirando, así que el hub
  la pide a la instalación y la sirve tal cual, con su `ETag` y su respuesta
  304, sin leerla entera en memoria. No viene con ningún control: una imagen no
  enchufa nada.

### Fixed

- **El primer día consolidado guardaba los contadores de por vida.** Al
  arrancar por primera vez, el relleno del histórico tomaba la lectura inicial
  de los contadores totales de la instalación y la escribía como si fuera la
  producción y el consumo de ese día. En una instalación recién montada, el
  primer día aparecía con 100,0 kWh producidos y 189,3 consumidos, cifras que
  no eran de ese día sino de toda la vida del inversor, y que además
  contaminaban las medias de siete y treinta días. Un día sin una lectura
  anterior con la que comparar es un día **sin datos** y ya no se guarda; un
  día cuya producción supera el tope configurado se descarta en vez de
  recortarse a un número inventado.
- **Las barras de los últimos catorce días por inversor venían multiplicadas
  por el porcentaje de reparto.** El cálculo esperaba una fracción y recibía un
  porcentaje, así que en una instalación con un solo inversor los 5,0 kWh de un
  día se dibujaban como 500,0. De paso, la cifra deja de ser una aproximación:
  esos catorce días se repartían con el porcentaje de *hoy*, cuando las filas
  diarias ya guardan el reparto real de cada día.
- **El ratón volvió a pintar lo que toca.** Los colores de la interfaz estaban
  escritos a mano dentro de una regla nativa de CSS que el motor de estilos no
  expande, así que seis de las clases de hover no generaban ninguna regla: las
  que colorean casi todo lo que se pulsa. Medido en el navegador, una entrada
  del menú tenía exactamente el mismo color antes y después de pasar el ratón
  por encima. Con ello se fue también una transición de 0,45 s que se colaba
  encima de los 150 ms del resto y hacía que los pocos hover que sí funcionaban
  reaccionaran con retraso.
- **El menú lateral se pliega con animación.** Medido en el navegador, doce
  muestras durante un plegado daban las doce el ancho final: no había
  transición, el menú saltaba. Ahora el lateral, el contenido y la barra
  superior se mueven juntos, y el texto se desvanece antes de que el ancho
  termine de encogerse para que no quede recortado a media palabra.
- **El texto secundario volvió a leerse.** Un alias de color heredado se
  mezclaba con el token de la aplicación y ganaba la partida, así que el tono
  de texto secundario se sustituía por un tono de **fondo** casi blanco. Afectó
  a los 167 sitios donde se usa. Queda una comprobación mecánica en la suite,
  porque el fallo era silencioso: ninguna regla puede declarar dos veces la
  misma propiedad.
- **Plegar el menú ya no te cambiaba de página.** El botón mandaba el destino
  en la dirección y el servidor lo buscaba solo en el cuerpo de la petición, así
  que llegaba vacío: plegar el menú en cualquier página que no fuera el resumen
  la sustituía por el resumen sin mover la URL. En un hub, donde no hay panel
  principal, la petición fallaba del todo y el lateral se encogía dejando
  dentro las etiquetas largas.
- **El ámbar de la marca era ilegible como texto en el tema claro.** Medido en
  el navegador sobre la entrada activa del menú, el ámbar como letra daba 1,98
  de contraste contra el fondo de la página y 2,15 contra una tarjeta blanca,
  cuando la norma de accesibilidad pide 4,5 para texto normal y 3,0 hasta para
  texto grande y controles. Afectaba a los cuarenta y seis sitios donde la
  aplicación escribe con el color de marca. El ámbar en sí no cambia, porque
  pinta bien un fondo, una barra o una gráfica y apagarlo habría deslucido los
  gráficos; lo que cambia es que el texto tiene ahora su propio tono, un ámbar
  tostado que mide 5,36 contra el fondo, 5,12 sobre la superficie del menú y
  5,80 sobre una tarjeta. En el tema oscuro ya se leía bien y se queda igual.
- **Una ventana sin nada registrado no es una ventana de ceros.** El histórico
  del cargador decía "sin histórico todavía, se va acumulando día a día" en
  cualquier periodo que sumara cero, también en una instalación con ciento
  treinta y seis días registrados a la que simplemente no se le enchufó el
  coche esa semana: negaba un histórico que existe y prometía algo que ya había
  pasado. El tablero del hub tenía la misma confusión con peor síntoma, una
  instalación recién puesta en marcha enseñaba "7 días 0,0" al lado de una
  gráfica en vivo con 6,7 kWh produciéndose, y la misma tarjeta se contradecía.
  Ahora un periodo con días registrados y sin cargas lo dice, una ventana sin
  ningún día enseña un guión en vez de una cifra que no tiene, y un cero real
  sobre días reales sigue siendo un cero.

### Removed

- **Una señal viva que no leía nadie.** El flujo de datos del panel incluía el
  estado de conexión en cada latido, en sus dos variantes, y ninguna plantilla,
  script o manejador lo miraba. El estado de la conexión ya le llega al lector
  por las alertas y por el propio flujo quedándose callado.

## [1.9.0] - 2026-12-21

### Added

- **Los topes diarios de energía se configuran.** Importación, exportación,
  carga, descarga y consumo tenían un tope fijo en el código (100, 25, 12, 12 y
  100 kWh/día) pensado para descartar la lectura absurda de una estadística
  rota, pero que recortaba días normales: en una instalación con batería de
  15 kWh, siete días quedaron clavados en 12,00 kWh cargados y dos en 100,00 de
  consumo, y el histórico guardaba ese número recortado. Ahora cada tope se
  edita en Ajustes junto al del inversor, los valores por defecto están por
  encima de cualquier casa y, si algún día llega a recortarse, queda anotado en
  el registro en vez de pasar desapercibido.

### Fixed

- **Una notificación push podía tumbar el servidor entero.** Cuando el servicio
  de push respondía con un error que no fuera 404, 410, 429 o 5xx (por ejemplo
  el 403 que devuelven FCM y Mozilla cuando las claves VAPID han cambiado y
  quedan suscripciones viejas guardadas), el aviso de error se formateaba
  asumiendo que había un error de red que no existía y el proceso se caía. Como
  la suscripción culpable solo se borra con 404 o 410, seguía en la base y cada
  alerta posterior repetía la caída: el servicio acababa reiniciándose en bucle
  por sus propias notificaciones.
- **Un cargador que se cae de la red ya no "termina de cargar".** Sin estado ni
  potencia, el motor de alertas no distinguía un corte de WiFi de una carga
  terminada: anunciaba el fin de una sesión que seguía abierta, con una hora de
  fin inventada, y al volver el aparato mandaba otro aviso de inicio de la misma
  sesión. El dato que separa los dos casos ya se calculaba para pintar "offline"
  en la pantalla del cargador; ahora las alertas también lo miran.
- **El resumen de las horas de silencio ya no se pierde.** Las alertas
  acumuladas de madrugada se borraban al enviarlas aunque el envío fallara, y el
  resumen solo se intenta una vez por hora, así que el usuario no llegaba a
  enterarse nunca. Además, con dos severidades del mismo aviso en cola, la
  primera se llevaba por delante las filas de la segunda, que mandaba igualmente
  un aviso con un recuento de alertas que ya no existían.
- **Una suscripción fallida a Home Assistant ya no deja datos congelados.** Si
  el comando de suscripción fallaba al reconectar (lo que ocurre si Home
  Assistant todavía está arrancando), no se reintentaba nunca y la lista
  quedaba marcada como enviada, así que ningún intento posterior mandaba nada.
  La conexión seguía dándose por buena, el panel enseñaba las últimas cifras
  indefinidamente y la alerta de "sin conexión" no saltaba. Ahora se reintenta
  con espera creciente y la conexión solo se considera sana con la suscripción
  confirmada.
- **El consumo de un día ya no se consolida a cero sin pinzas.** En una
  instalación sin contadores de consumo, el consumo calculado a partir del
  balance de energía se descartaba y el día se guardaba con 0, aunque la
  pantalla de hoy mostrara el valor correcto con esos mismos datos: el mismo día
  pasaba de 18 kWh a 0 al día siguiente, con la autosuficiencia a 0 % y un
  informe diario que decía "Consumo 0 kWh".
- **Porcentajes negativos de autoconsumo y autosuficiencia.** Solo se recortaban
  por arriba, así que importar más de lo consumido (batería cargada desde la
  red) daba un porcentaje negativo que se colaba en el aviso diario y dejaba una
  barra rota en el panel.
- **La vuelta atrás del actualizador no podía recuperar el servicio.** Medido en
  una instalación real: la copia de seguridad del binario se guarda a propósito
  sin permisos de ejecución para el servicio, y la vuelta atrás la restauraba
  tal cual, de modo que cualquier reversión dejaba un binario que el servicio no
  podía ejecutar. Además, el ajuste de permisos del directorio daba por hecho un
  propietario concreto y en una instalación hecha a mano dejaba al servicio sin
  acceso a su propio directorio de trabajo. Ahora se comprueba, antes de
  reiniciar, que el servicio puede ejecutar el binario nuevo, y si la vuelta
  atrás no consigue levantarlo queda avisado en el registro.

## [1.8.0] - 2026-12-21

### Added

- **Plegar el menú y cambiar de tema ya no recargan la página.** Los dos eran
  formularios con redirect, así que la interfaz entera se repintaba y perdía la
  posición del scroll, los paneles abiertos y el estado de las gráficas,
  mientras el resto de la navegación ya se actualizaba en sitio. Ahora el
  cambio se aplica al instante y el servidor parchea solo las zonas del marco.
  Sin JavaScript el formulario sigue funcionando como siempre.
- **Aviso cuando el binario en marcha no es la versión publicada.** Si alguien
  copia a mano un binario de desarrollo sobre un despliegue, el actualizador
  decía "estás al día" sobre un código que no era esa versión. Ahora compara la
  versión compilada con la del marcador, lo advierte en Ajustes y ofrece la
  release en lugar de dar por buena la paridad.

### Fixed

- **Picos de consumo inventados con contadores de poca resolución.** Un contador
  que avanza de 0,1 en 0,1 kWh solo salta cada varios tramos, y cargar el
  escalón entero al tramo donde salta convertía un consumo real de 0,2 kW en un
  pico de 1,2 kW rodeado de ceros. El incremento se reparte ahora entre los
  tramos que cubre: la energía del día no cambia y la curva deja de inventar
  picos. Con un contador fino el resultado es idéntico al anterior.
- **La primera carga mostraba todos los indicadores a cero.** Cada número
  animado se servía como cero y lo contaba el navegador, así que una
  instalación recién montada parecía estar calculándolo todo a cero aunque la
  API devolviera cifras reales. Ahora el HTML ya trae el valor del servidor.
- **La batería informaba potencias mil veces mayores.** Un sensor que reporta
  vatios se trataba como kilovatios: 55 W salían como "55,00 kW" en el flujo de
  energía y en la serie del día. La unidad se detecta ahora de la entidad, como
  ya se hacía con la red, y se puede fijar a mano.
- **La capacidad de la batería estaba fijada a 5 kWh.** El indicador de carga y
  las tarjetas del resumen usaban ese valor en vez de la capacidad instalada que
  ya está configurada en la topología.
- **El estado de un sensor se perdía con las actualizaciones de solo
  atributos.** Home Assistant envía diferencias que a veces solo tocan
  atributos; al aplicarlas, Helios se quedaba sin el valor del sensor y el panel
  mostraba un 0% de batería hasta la siguiente lectura completa.
- **Las etiquetas del tablero del hub salían siempre en castellano.** Eran el
  único texto de las plantillas con el idioma fijado: un hub en inglés mezclaba
  "Producción", "Consumo", "7 días" y "30 días" entre texto traducido.
- **Un sitio del hub podía quedarse sin token al pasar de envío a consulta.** El
  alta lo impedía pero la edición no, así que el tablero llamaba a la
  instalación sin credencial y mostraba un 401 sin explicar que faltaba el
  token. Al dejar el modo de envío, su credencial se revoca de verdad.

## [1.7.1] - 2026-12-19

### Fixed

- **El hub informaba la versión de otra instalación.** Cuando el hub convive en
  la misma máquina con una instalación normal de Helios y su envfile no define
  `RELEASE_MARKER`, el hub escribía su marcador de versión en un sitio y leía el
  del vecino, de modo que `/api/version` anunciaba una versión que no era la
  suya. Ahora avisa en el arranque si detecta ese caso y la documentación del
  hub incluye la línea que hay que poner en el envfile.
- **Verificación de la app Android tras rotar la clave de firma.** La respuesta
  de `/.well-known/assetlinks.json` publica ahora la huella actual y la anterior,
  que es lo que Digital Asset Links espera durante un cambio de clave. Con una
  sola huella, una instalación firmada con la clave nueva no verificaba y la app
  se abría con la barra del navegador.

## [1.7.0] - 2026-12-18

### Added

- **Instalaciones que el hub no puede llamar (modo envío).** Hasta ahora el hub
  solo sabía pedir el resumen a cada instalación, así que una casa tras CGNAT, o
  una que su dueño no quiere publicar, se quedaba fuera. Ahora una instalación
  se puede dar de alta en modo envío: es ella la que publica su resumen en el
  hub, solo con conexiones de salida y sin abrir ningún puerto nuevo. La
  credencial es por instalación, se enseña una sola vez y en el hub solo queda
  su huella, así que regenerarla invalida la anterior. En el tablero la tarjeta
  está en línea mientras el último envío sea de hace menos de tres minutos,
  pasa a datos antiguos hasta los diez y a sin conexión después, retirando las
  cifras: una instalación que dejó de enviar no sigue enseñando lo de antes
  como si fuese de ahora. Se configura en la instalación con `HUB_URL`,
  `HUB_PUSH_TOKEN` y `HUB_PUSH_INTERVAL_SECONDS`.
- **El hub se presenta como lo que es.** Con `HELIOS_MODE=hub`, la instancia se
  llama "Helios Hub" en el título del navegador, la pantalla de acceso, la
  barra lateral y el manifiesto de la PWA, conservando los mismos iconos y
  alcance. Antes se instalaba como app con el nombre de la aplicación de una
  instalación. La versión sigue siendo la misma que la de la instalación, a
  propósito: el actualizador compara contra la última publicada del
  repositorio.

## [1.6.1] - 2026-12-13

### Fixed

- **Eje vertical de la gráfica del día adaptativo.** El dominio quedaba clavado
  en 5 kW aunque el día fuese flojo, así que un día que no pasaba de 3 kW
  desaprovechaba un tercio del alto del gráfico. Ahora el eje sigue al pico del
  día (mínimo 1 kW) y el paso de las etiquetas se calcula solo: un día de
  2,8 kW llega a 4, uno de 6,4 kW a 7 con etiquetas de 2 en 2.

## [1.6.0] - 2026-12-05

### Added

- **Histórico por inversor.** Página nueva `/inversores/historico`, con el
  mismo selector de periodo que el histórico (día, semana, mes y año, con
  flechas y "hoy"): producción de cada inversor en el periodo con barras
  apiladas, la producción total del día como línea discontinua, tarjetas por
  inversor con su aportación y el reparto en donut. En el día se pinta además
  la potencia de cada inversor tomada de la serie del día. Se abre desde el
  botón "Histórico por inversor" de `/inversores` y conserva el inversor
  elegido al cambiar de periodo.
- **Iconos de marca nuevos.** Sol con rayo recortado, en versión clara y
  oscura: favicon dual (el navegador pinta el que cuadra con su tema), PWA,
  icono de iOS y el set completo en `helios-icons/`. La landing estrena
  `favicon.svg`.

## [1.5.0] - 2026-12-02

### Added

- **Hub de instalaciones.** Cada instalación sigue siendo independiente, con su
  base de datos, su usuario y su login. Una instancia más, en otra URL, puede
  agregarlas todas sin tocar ninguna de ellas:
  - **Contrato de resumen.** `GET /api/site/summary` (versión 1) devuelve
    producción y consumo de hoy, estado en vivo y ventanas de 7 y 30 días con
    serie diaria y `days_with_data`. Funciona solo con la base de datos para
    días cerrados, y devuelve `null` en vez de ceros cuando no hay dato o no hay
    Home Assistant. Se autentica con sesión o con un token de API de lectura.
  - **Registro de instalaciones.** Tabla `hub_sites` con nombre, URL, color,
    orden y token de API cifrado con AES-GCM. La API nunca devuelve el token.
    Alta, edición, prueba de conexión y borrado desde `/hub/sites`.
  - **Tablero `/hub`.** Una tarjeta por instalación con producción y consumo de
    hoy, autoconsumo, red, batería, totales de 7 y 30 días, versión y estado.
    La tarjeta entera abre el Helios de esa instalación. Consulta en paralelo
    con 1,5 s de timeout por sitio, caché de 30 s en memoria y estados `ok`,
    `stale` y `offline`. Los totales solo suman las instalaciones que responden.
    No se guarda nada.
  - **Modo hub.** `HELIOS_MODE=hub` convierte la raíz en el tablero: las páginas
    de instalación redirigen a `/hub` y los ajustes pierden topología, conexión,
    extensiones y precios.

### Changed

- La CI se puede lanzar a mano con `workflow_dispatch` cuando un evento no
  llega.

## [1.4.0] - 2026-11-30

### Added

- **Página del coche en la UI Go.** El backend ya calculaba el estado del BYD y
  exponía las acciones, pero no había vista: solo el panel de ajustes. Ahora hay
  página `/coche` con gauge de SOC por tramos, autonomía, cuentakilómetros,
  temperaturas, estado de puertas, ventanas y centinela, acciones de admin
  (bloqueo, carga al máximo, programación, forzar consulta, luces, localizar,
  ventanas), horario de carga, presiones, consumos (recientes, 50 km, hoy y
  total) y mapa. Aparece en el menú solo si el módulo BYD está activado, y
  muestra un esqueleto "Sin conexión" cuando el coche no responde.

## [1.3.2] - 2026-11-30

### Fixed

- **Un sensor de red en vatios se usaba como kilovatios.** Con la red leída de
  un sensor de potencia, la app asumía kW, así que un sensor en W multiplicaba
  por 1000 la red y, con ella, el consumo de la casa y todo lo que sale del
  balance. Ahora la topología admite la unidad de los sensores de red, y si no
  se declara se toma la que publica Home Assistant. Los sensores ya en kW no
  cambian de comportamiento.

## [1.3.1] - 2026-11-30

### Fixed

- **El primer informe diario tras actualizar a 1.3.0 no salió.** La clave que
  guarda lo ya enviado se reutilizó de 1.2.x, donde significaba la fecha de
  envío, así que su valor coincidía con el día a informar y el proceso lo dio
  por enviado. Ahora usa una clave propia y el journal dice el motivo cuando no
  envía (ya enviado, aún no toca, fuera de ventana).

## [1.3.0] - 2026-11-29

### Changed

- **El informe diario cubre el día completo.** Antes salía al anochecer con los
  datos de 00:00 hasta esa hora, así que la tarde y la noche no aparecían en
  ningún informe. Ahora se envía a la hora configurada (00:05 por defecto) con
  el día natural cerrado, de 00:00 a 24:00, y las cifras coinciden con el
  histórico. El aviso del anochecer se queda como avance del día, con su hora de
  corte en el texto.

- **La hora del informe diario se configura en Ajustes** (por defecto 00:05) y
  el informe no se encola durante las horas de silencio, que lo fundían con el
  resumen de alertas y perdían los números.

- **El informe se apoya en la fila consolidada del día**, así que lleva las
  mismas cifras que el histórico. Si no hay fila, no se envía y se reintenta
  cada quince minutos dentro de las seis horas siguientes.

### Fixed

- **Las pestañas del perfil en Ajustes no abrían.** Los paneles de contraseña y
  notificaciones usan `peer-checked` sobre un checkbox que no llevaba la clase
  `peer`, así que el resaltado funcionaba y el contenido no aparecía nunca. Toda
  la sección de notificaciones quedaba fuera de alcance.

- **Cerrar sesión no pedía confirmación.** Ahora el botón despliega la pregunta
  con Salir y Cancelar, y el envío vive en ese segundo paso.

- **Los KPI de un día pasado sin fila consolidada sumaban también el día
  siguiente**, porque la consulta a Home Assistant devuelve el día posterior al
  rango pedido. Un día daba el doble de energía.

## [1.2.12] - 2026-11-18

### Added

- **Varias baterías por instalación.** La topología admite más de una batería y
  se suman en el directo, en el balance, en las series de cinco minutos y en los
  KPI, así que deja de ser un caso especial tener dos acumuladores.

- **Energía del cargador sin contador.** Los cargadores cuyo firmware no publica
  un contador de energía fiable (el portátil Feyree, sin ir más lejos) acumulan
  la energía integrando la potencia: cada minuto en el directo y, para los días
  pasados, a partir del historial del recorder. El reparto solar sigue saliendo
  del balance y solo se descarta la muestra vieja o el hueco de datos, nunca se
  inventa energía.

### Fixed

- **La flecha del histórico del cargador navega.** En la vista de semana se
  ignoraba el ancla de la URL, así que pulsar la flecha volvía a pintar la misma
  semana y parecía no hacer nada.

- **El chip "Hoy" solo sale cuando toca.** En la tarjeta de histórico del
  cargador aparecía siempre, también estando ya en la semana en curso.

## [1.2.11] - 2026-11-14

### Added

- **Estado del cargador por HTTP.** Nueva ruta `GET /api/charger/state`, pensada
  para clientes que no pueden mantener una conexión de eventos abierta, como el
  widget de Android. Devuelve si hay cargador configurado y, por cargador, si
  está cargando, conectado, la potencia, la energía de la sesión y el estado del
  interruptor. Con la extensión apagada responde lista vacía, no error.

## [1.2.10] - 2026-11-14

### Fixed

- **Comprobar actualizaciones ya no miente.** Cuando la consulta a GitHub fallaba
  o no se podía leer la versión instalada, la pantalla decía "estás al día" sin
  ningún error. Ahora explica el motivo en rojo y solo afirma que estás al día
  cuando de verdad ha comparado las versiones.

## [1.2.9] - 2026-11-14

### Fixed

- **Los interruptores de Ajustes se mueven.** Al alternar un interruptor, la
  pista cambiaba de color pero la bolita se quedaba a la izquierda. El selector
  que debía moverla solo alcanza a un hermano del checkbox, y la bolita está
  dentro de la pista. Ahora se mueve de verdad, con recuento de 16 px, y solo
  con su propio interruptor.

## [1.2.8] - 2026-11-14

### Added

- **El servidor publica los asset links de la app de Android.** La ruta
  `/.well-known/assetlinks.json` sirve el nombre de paquete y la huella del
  certificado de firma, que es lo que Chrome exige para abrir la app a pantalla
  completa en lugar de como una pestaña con barra de direcciones. Va en el
  binario y no en el proxy porque tiene que responder en cada origen al que se
  apunte la app.

## [1.2.7] - 2026-11-14

### Added

- **Tokens de API para clientes que no son el navegador.** En Ajustes hay una
  sección nueva para crear tokens con nombre, permisos y caducidad opcional.
  Sirven para una app o un script que no puede usar la sesión del navegador: se
  envían en la cabecera `Authorization: Bearer` y el widget de Android que viene
  detrás los usará. Un token de solo lectura consulta datos, y con escritura
  puede encender el cargador y actuar sobre el coche. Las rutas de usuarios y de
  actualización siguen exigiendo sesión de navegador. El token se muestra una
  sola vez, en la base solo queda su hash y se puede revocar al momento.

### Fixed

- **La landing habla del binario de Go.** El texto de "cómo funciona" y la
  respuesta sobre consumo seguían describiendo un servicio Node.js. Ahora dicen
  lo que hay: un único binario en Go con SQLite embebida.

## [1.2.6] - 2026-10-31

### Added

- **La tarjeta del cargador avisa de la programación.** Al programar una carga,
  la tarjeta muestra "Programado HH:MM · X h" con un botón "Detener
  programación", y el formulario desaparece hasta que cancelas el plan. Cuando
  la carga programada está en marcha, la tarjeta enseña la hora de fin
  ("Cargando hasta las HH:MM").
- **Avisos de inicio y fin de carga programada.** Dos notificaciones push nuevas
  (activadas por defecto) avisan cuando arranca la carga programada y cuando
  termina. Las cargas manuales no avisan.

### Fixed

- **El estado del cargador se actualiza solo.** La tarjeta pasaba de "En reposo"
  a "Cargando" solo al recargar la página: ahora el cambio llega al momento por
  el canal de eventos.
- **Apagar el cargador cancela la programación activa.** Antes, al apagar
  durante una carga programada, el aparato se volvía a conectar solo a la hora
  prevista. Ahora apagar corta la carga y elimina el plan. El botón "Detener
  programación" cancela solo el plan y deja la carga en marcha.
- **No se puede programar una segunda carga con otra ya activa.** La tarjeta lo
  impedía por su cuenta, pero el servidor aceptaba el segundo plan: ahora
  responde con un aviso claro.
- **Las entidades nuevas de Home Assistant funcionan sin reiniciar.** Al cambiar
  una entidad en la configuración (por ejemplo el temporizador de la
  programación), el servidor la empieza a leer al guardar. Antes hacía falta
  reiniciar el servicio.

## [1.2.5] - 2026-10-30

### Added

- **Las gráficas se refrescan solas cada minuto.** La curva del panel, la del
  cargador, las de batería y las de inversores se piden de nuevo cada minuto y
  se sustituyen en el sitio, sin recargar la página. Antes solo se movían los
  números y una gráfica actualizada obligaba a refrescar a mano.

### Fixed

- **El cargador apagado dice "Desconectado".** Antes, cuando el aparato estaba
  simplemente apagado, la tarjeta contaba minutos "sin datos" como si hubiera
  una avería. Ahora distingue un aparato ausente de un aparato que dejó de
  publicar.
- **El inicio de sesión ya no se rechaza con "origen no permitido".** El guard
  de origen también cubría el formulario de entrada, y algunos navegadores
  envían un origen nulo al enviarlo: la petición moría en un 403 antes de llegar
  al formulario. Las rutas de entrada aceptan ese caso, y el resto de peticiones
  mantiene el filtro intacto.
- **El log deja de llenarse de avisos de cabecera duplicada.** El envoltorio del
  límite de cuerpo escribía la cabecera después del primer vaciado del flujo de
  eventos, así que Go avisaba de una cabecera superflua en cada conexión.

## [1.2.4] - 2026-10-30

### Added

- **Aviso de dato viejo en la tarjeta del cargador.** Cuando la potencia lleva
  más de diez minutos sin actualizarse, la tarjeta muestra "Sin datos desde hace
  N min" en lugar de un 0 kW que parece una lectura real. Algunos cargadores
  dejan la conexión abierta sin enviar ningún dato, así que el cero era una
  mentira silenciosa.

### Changed

- **Las estadísticas del cargador salen de la contabilidad propia.** El bloque
  de la tarjeta muestra "Energía hoy" y "Total acumulado" calculados por Helios a
  partir de los kWh que ya acumula por cargador y día. Antes se leían del contador
  del aparato, y el cargador portátil no publica ese dato: enseñaba un total de
  0,0 kWh y una sesión vacía. Ahora la cifra es la misma para los dos cargadores y
  no depende del firmware.
- **Los botones de amperaje se generan con el rango real del aparato.** Si el
  cargador expone su corriente como una entidad con mínimo, máximo y paso, los
  botones salen de ese rango y el valor aplicado siempre aparece marcado. En
  rangos anchos se mantienen los valores de siempre para no llenar la tarjeta de
  botones.

### Removed

- La fila "Sesión" y el total leído del contador del aparato, que en el cargador
  portátil salían vacíos o a cero porque su firmware no los reporta.

## [1.2.3] - 2026-10-28

### Changed

- El gráfico de histórico arranca el eje vertical en 5 y solo crece cuando el pico de producción o consumo lo exige. Antes la escala se ajustaba al máximo del día, así que los días flojos quedaban con un eje incómodo de leer.

## [1.2.2] - 2026-10-28

### Added

- **Recálculo único del reparto FV del histórico del cargador.**
  `helios-server recompute-charger-pv` reescribe `daily_charger.pv_kwh` de los
  días ya cerrados con el criterio del balance, para deshacer los días que
  quedaron guardados con el reparto de las pinzas. Recorre la misma ventana de
  nueve días que el backfill del cargador y no toca hoy, que lo sigue acumulando
  el tick de cada minuto. Los días sin balance utilizable (sin contador, contador
  caído o contador que retrocede) quedan intactos y salen en el resumen con su
  motivo. Es idempotente: una segunda pasada no reescribe nada. No se ejecuta en
  el arranque ni en el cron, solo cuando se lanza el subcomando.

### Fixed

- **El reparto de fotovoltaica del cargador deja de usar las pinzas.** La parte
  de la carga del coche que venía del sol se estimaba con las tres pinzas de
  potencia como "resto de casa", así que se calculaba sobre una base hasta siete
  veces menor que la real (pinzas a 407 W con la casa consumiendo 3115 W el
  28-Oct-2026) y casi toda la carga salía como solar. Ahora el reparto usa el
  mismo balance que el consumo en vivo (producción + red - batería), tanto en el
  acumulador al vuelo como en la consolidación de días, y descuenta siempre el
  cargador de ese balance, que es de casa entera. Las pinzas quedan como detalle
  por circuito y solo se usan si no hay fuente de red configurada, igual que en
  el KPI de consumo. Con la fuente de red configurada y caída no hay balance, así
  que la fotovoltaica de ese tramo queda sin dato en lugar de escribirse con una
  cifra inventada.

## [1.2.1] - 2026-10-28

### Fixed

- **El consumo de hoy ya no sale de las pinzas.** El consumo en vivo y el del
  día en curso se calculan con el balance de contadores (producción + red -
  batería), el mismo criterio que Home Assistant y que los días ya consolidados.
  Las tres pinzas no cubren la casa y dos podían estar paradas, así que el total
  salía hasta siete veces por debajo (6,89 kWh frente a 20,0 kWh medidos en
  Home Assistant) y la red derivada mostraba exportación inexistente. Las pinzas
  quedan como detalle por circuito y, cuando el balance no se puede calcular, el
  consumo se muestra como no disponible en lugar de con una cifra errónea.

## [1.2.0] - 2026-10-28

### Added

- **La app abre sin red.** El service worker guarda la última página visitada y
  los estáticos, así que con el móvil sin cobertura se ve el último estado
  conocido en lugar de la pantalla de error del navegador. Los datos en vivo
  (`/api/` y `/ui/`) y el inicio de sesión nunca se cachean, y una página que no
  se había abierto muestra un aviso de "sin conexión" con botón de reintento.

- **`helios-update.sh --check`.** Dice si hay una release más nueva sin
  descargar ni instalar nada: `al dia: 1.2.0` o
  `disponible: 1.3.0 (instalada: 1.2.0)`. No toca el marcador ni el estado del
  actualizador.

### Security

- **Cierre de la auditoría post-migración (29 hallazgos).** Se corrigieron dos
  fallos altos, quince medios y doce bajos detectados tras el port a Go. Los dos
  altos permitían a cualquier usuario autenticado guardar una clave de inversor
  que acababa emitida como expresión Datastar, y publicar releases con acciones
  mutables y permiso de escritura sobre todo el repositorio.

- **Claves y configuración validadas.** La clave del inversor queda limitada a
  entre 1 y 20 caracteres `[a-z0-9-]`, se valida antes de guardar y se sanea al
  normalizar valores ya almacenados. Escribir la configuración global, listar
  usuarios y leer la auditoría exige ahora rol de administrador.

- **Sesiones que mueren cuando deben.** Borrar un usuario elimina sus sesiones en
  la misma transacción, restablecer una contraseña las revoca y una sesión cuyo
  usuario ya no existe se rechaza. Un administrador tampoco puede quitarse el rol
  a sí mismo.

- **Entrada y conexiones acotadas.** El cuerpo de las peticiones se limita a 1 MiB
  (12 MiB en subidas de imagen) y responde 413 si se declara o se envía de más.
  El servidor fija tiempos de cabecera, lectura e inactividad y un tamaño máximo
  de cabeceras. El limitador de acceso solo acepta `X-Forwarded-For` de los
  proxies configurados, purga intentos antiguos y ya no se puede esquivar rotando
  la dirección declarada.

- **Navegador más estricto.** El redirect posterior al acceso rechaza caracteres
  de control, separadores codificados, barras invertidas, userinfo y URLs
  absolutas. Las rutas de la interfaz envían `Cache-Control: no-store`, el service
  worker deja de cachear navegaciones y borra la caché anterior al activarse. Las
  mutaciones del navegador rechazan un `Origin` o `Referer` de otro host. Todas
  las respuestas llevan `nosniff`, `X-Frame-Options`, `Referrer-Policy` y
  `Permissions-Policy`. Los avatares y las imágenes de cargador se decodifican,
  se limitan por número de píxeles, se verifican contra el formato declarado y se
  recodifican antes de guardarse.

- **Integraciones salientes sin SSRF ciego.** Las suscripciones push solo admiten
  HTTPS sin userinfo y rechazan loopback, rangos privados, link-local, CGNAT y
  reservados, validan la IP durante el dial, no siguen redirecciones, tienen
  tiempo límite y envían con un máximo de cuatro en paralelo. Home Assistant exige
  TLS fuera de loopback salvo opt-in explícito de laboratorio, y el WebSocket, las
  respuestas REST y el histórico quedan acotados a 1 MiB, 8 MiB y 50000 filas.

- **Actualizador y release endurecidos.** El progreso vive en un directorio
  propiedad de root fuera del path escribible por el servicio y se publica por
  enlace, sin seguir symlinks. El binario y los backups quedan de root con modos
  restringidos, las descargas solo por HTTPS con redirecciones, tiempo y tamaño
  acotados, y solo se actualiza a una versión estrictamente mayor. Si el health
  check falla se revierten binario y marcador juntos. Las acciones del workflow se
  fijan por SHA completo, `contents: write` se queda solo en el job de release, el
  tag llega por entorno con validación semver y Tailwind y Gitleaks se verifican
  por SHA-256.

- **Build y logs.** `web-check`, la release y la landing fallan si hay artefactos
  generados modificados o sin rastrear. `web-check` descarga el binario de
  Tailwind de la arquitectura del runner (x64 o arm64), así que la matriz de
  release compila en ambas. Los logs sanean rutas y valores, redactan
  los endpoints push hasta esquema y host, y ocultan credenciales, query y
  fragmento de la URL de Home Assistant.

- **Permisos en disco.** El directorio de datos se crea con 0700 y la base, el WAL
  y el SHM quedan con 0600, incluidos los ficheros que ya existían.

- **Nota de actualización.** Tras actualizar conviene revisar `TRUSTED_PROXIES`: si
  está vacío, las cabeceras de proxy se ignoran. El proxy inverso debe conservar
  el `Host` original, y `HAOS_ALLOW_INSECURE` es solo para laboratorio.

## [1.1.8] - 2026-10-25

### Added

- **El histórico anual deja de ser un adorno.** El mapa de calor permite elegir
  entre producción, consumo y autoconsumo (naranja, azul y verde), y cada
  métrica escala sus niveles sobre su propio máximo. Al pasar el ratón por un
  día se ve la fecha y su cifra; al pulsarlo se abre una ficha con el reparto
  solar directa, batería y red de ese día y un botón para ir a él. La tarjeta
  se adapta al ancho disponible y la leyenda usa cuadros del tamaño exacto de
  las celdas.
- **Todas las gráficas responden al ratón.** El dashboard, el día de cada
  inversor, la comparativa, la potencia y el estado de carga de la batería, la
  semana de balance, la curva y el histórico del cargador, las dos vistas del
  histórico y los últimos catorce días muestran una línea de cursor y un
  bocadillo con la hora y el valor de cada serie. En los donuts de origen de la
  energía el sector bajo el ratón se amplía y su dato sustituye al total en el
  centro.
- **Las pestañas se arrastran en el móvil.** En el cargador (de pared y
  portátil) y en inversores (Solis, Fox y comparativa) la tarjeta se coge con el
  dedo: la vecina asoma mientras se desliza, el gesto encaja si pasa de un 22 %
  del ancho y ofrece resistencia en los extremos. No hay recarga ni consulta al
  servidor, porque las dos caras ya vienen pintadas.
- **Las alertas de la campana se pueden dar por vistas.** Cada aviso lleva un
  check que lo quita de la lista sin recargar, y el punto de la campana
  desaparece cuando no queda ninguno. Se guarda por usuario y un aviso que
  vuelve a ocurrir se muestra otra vez.

### Changed

- **Cambiar de pestaña o de periodo ya no recarga la página.** Las pestañas del
  cargador y de los inversores, el selector Semana/Mes/Año, las flechas, el chip
  "Hoy" y el interruptor de normalizar la comparativa piden solo el fragmento
  que cambia y lo reemplazan en su sitio, con las gráficas reanimándose.
- **La batería cabe en una tarjeta.** El estado de carga con sus datos y el
  reparto de origen de la energía comparten una sola tarjeta en una fila, con el
  arco y el anillo al mismo tamaño, los textos juntos y el aire repartido por
  igual a los dos lados del separador.
- **El cargador solo enseña lo que el aparato publica.** Si el dispositivo no
  expone potencia, temperatura o energía total, esas filas desaparecen en vez de
  mostrar ceros o "—". El cargador portátil (cuya integración en la nube lleva
  días caída) muestra únicamente su sesión y un aviso de que aún no hay
  histórico, en lugar de una gráfica plana.
- **Las fotos del cargador se guardan en JPEG cuando no tienen transparencia.**
  Pasan de 380 KB a unos 12 KB, se sirven con ETag y respuesta 304, y aparecen
  con un fundido de 0,45 s que tapa el pintado por franjas. Además se suben
  desde un único icono: al elegir el fichero se envía solo y la página vuelve a
  la misma pestaña.
- **Fuera la SPA: un solo binario.** La app React (`app/`) se ha retirado del
  repositorio. El binario Go sirve ya la API y la interfaz templ, y los
  estáticos raíz (favicon, iconos, `manifest.webmanifest`, `sw.js` y la imagen
  de "sin datos") van embebidos en el ejecutable: desaparecen `public/`, la
  variable `STATIC_DIR` y el flag `HELIOS_UI`, y no queda ningún paso de `npm`
  ni bundle de cliente que desplegar.
- **CI más corta.** Se eliminan los jobs de frontend y de end-to-end (necesitaban
  Node y el build de Vite). Quedan las pruebas del servidor, el build de la
  landing y el escaneo de secretos.
- **La release publica un único artefacto.** El workflow de release deja de
  empaquetar el frontend: sube el binario por arquitectura y los checksums.
  `deploy/helios-update.sh` descarga y verifica solo el binario, y mantiene el
  backup y el rollback automático si el servicio no responde.

### Fixed

- El histórico del cargador mostraba una gráfica vacía cuando el aparato no
  había cargado nada, porque el criterio de "hay datos" incluía la producción
  solar de la casa. Ahora dice que todavía no hay histórico.
- La subida de la foto del cargador volvía siempre al primer cargador: ahora
  conserva la pestaña desde la que se subió.

### Removed

- La app React, sus pruebas end-to-end, `app/public/` y la caché de `npm` en CI.

## [1.1.7] - 2026-10-24

### Changed

- **La línea de autoconsumo del histórico se dibuja.** En las gráficas de
  semana, mes y año el trazo discontinuo verde se traza de izquierda a derecha
  con la misma animación que las barras, y los puntos aparecen a su paso.
  Respeta el interruptor de animaciones y se reinicia al cambiar de periodo.

## [1.1.6] - 2026-10-24

### Changed

- **Cambiar de sección ya no recarga la página.** Los enlaces del menú piden
  solo el contenido de la sección destino y se parchean el contenido, el
  encabezado y el estado del menú; el armazón (logo, barra lateral, cabecera) y
  la conexión en vivo se mantienen. En acceso remoto cada recarga costaba una
  ida y vuelta completa (114 ms de TTFB medidos al dominio) y Firefox dejaba el
  viewport vacío durante la espera: ese era el parpadeo al cambiar de menú.
  Atrás y adelante del navegador siguen funcionando.

## [1.1.5] - 2026-10-24

### Fixed

- **La página se quedaba vacía un instante al cambiar de menú (Firefox).** Al
  navegar, Firefox vacía el viewport mientras el documento nuevo espera a las
  hojas de estilo que bloquean el render, y entre ellas estaba la de Google
  Fonts: otro dominio, con su ida y vuelta en cada cambio de página. Medido con
  capturas sin pérdida, había un fotograma con la página entera vacía.
- **Las fuentes ahora se sirven desde la propia app** (`/assets/fonts`). Inter y
  Space Grotesk son variables, así que un único fichero por familia cubre todos
  los pesos (76 KB en total) y de paso desaparece la petición a Google.

## [1.1.4] - 2026-10-24

### Fixed

- **El histórico diario dejó de crecer.** El servidor Go no tenía ningún proceso
  que consolidara el día: `daily` solo se escribía en el backfill inicial, que
  únicamente corre con la tabla vacía. El histórico se quedó parado en la fecha
  de ese backfill y días como el 22 y el 23 de octubre salían como "sin datos
  para este periodo". Ahora, al arrancar y cada 30 minutos, se rellenan los días
  que falten desde el último consolidado (idempotente y sin escribir nunca el
  día en curso, que sigue siendo parcial).

## [1.1.3] - 2026-10-24

### Fixed

- **Fogonazo al cambiar de menú (visto en Firefox, tema oscuro).** Firefox pinta
  el documento nuevo antes de aplicar la hoja de estilos externa, y el color de
  fondo solo estaba en esa hoja: se veía un instante en blanco. Ahora el fondo y
  el `color-scheme` van en un `<style>` en línea en el `head`, con
  `prefers-color-scheme` para el tema automático. Medido retrasando la hoja 400
  ms: el fotograma del primer pintado pasa de brillo 255 (blanco) a 13 (fondo
  oscuro) en tema oscuro.

## [1.1.2] - 2026-10-24

### Fixed

- **Parpadeo de las zonas comunes al cambiar de menú en escritorio.** La
  transición de navegación entre páginas capturaba la página entera, así que el
  sidebar (logo, menú, ajustes) se fundía junto con el contenido aunque no
  cambiara. Ahora esa transición solo se aplica en móvil, donde está diseñada,
  y en escritorio el único cambio es la entrada del ítem activo.

## [1.1.1] - 2026-10-24

Auditoría de la 1.1 (staticcheck, govulncheck, `go test -race` y revisión de las
fronteras de entrada).

### Fixed

- **La interfaz no se actualizaba sola.** El hub de SSE salía del broadcast
  cuando no había clientes de la API antigua, y la UI nueva suscribe en otra
  pool: el stream solo entregaba el estado inicial. Además esa segunda pool se
  recorría fuera del mutex, con riesgo de `fatal error: concurrent map
  iteration and map write`.
- **El límite de 8 MB de la foto del cargador no existía.** Se instalaba
  después de leer el formulario, que ya había consumido la petición entera.
  Ahora el tope va antes y además se rechazan las imágenes con más de 40
  megapíxeles antes de decodificarlas (un PNG de 300 bytes podía pedir 3,6 GB).
- Tres vulnerabilidades en `golang.org/x/image` (decodificación WebP/VP8L)
  corregidas subiendo a v0.47.0.
- El caché de series podía quedarse bloqueado para siempre si una consulta
  entraba en pánico: la liberación del single-flight no estaba en un `defer`.
- Un administrador podía cambiarse el rol o borrar su propia cuenta: el guard
  de "no sobre uno mismo" comparaba el nombre de usuario con el id del
  objetivo. De paso, el `user_id` de esas entradas de auditoría ya es el id.
- Precios con `NaN`/`Inf` pasaban la validación de rango.
- Redirección abierta por barra invertida (`/\host`) en los endpoints sin
  sesión.

### Changed

- Limpieza del código muerto que marcaba `staticcheck`.

## [1.1.0] - 2026-10-24

### Added

- **Interfaz nueva servida desde el propio backend (templ + Datastar).** Las
  seis pantallas (panel, inversores, batería, histórico, cargador y ajustes)
  se renderizan en el servidor, sin JavaScript de aplicación: solo el runtime
  de Datastar para el tiempo real, un helper estático de gestos (deslizar
  pestañas) y el service worker. La app React sigue en `app/` y se puede
  arrancar con `HELIOS_UI=react`, pero producción usa `HELIOS_UI=templ`.
- **Preferencias de apariencia** en Ajustes: tres estados de tema (sistema,
  claro, oscuro), acentos, densidad y un interruptor de animaciones, guardados
  por dispositivo en cookie.
- **Precios de la energía, nombre y ubicación de la instalación** en Ajustes,
  guardados en la base de datos. Con ubicación configurada, las horas de sol
  se calculan en local (SunCalc portado a Go) en vez de depender de Home
  Assistant, y el autocompletado de municipios funciona sin conexión.
- **Flujo de energía rediseñado** en el panel: puntos de compra/venta a red,
  SOC en el nodo de batería, colores semánticos y la casa como fuente
  dominante, con tests propios.
- **PWA**: el layout enlaza el manifest y registra el service worker, así que
  la app se puede instalar y seguir recibiendo notificaciones push.

### Changed

- Las animaciones de las gráficas (barras, áreas, quesitos, arco solar y
  contadores) son CSS puro y se disparan al cargar la página. Se retiraron las
  ligadas al scroll: dejaban las gráficas a medio dibujar cuando ya estaban en
  pantalla, y las barras del histórico se quedaban sin animar al cambiar de
  periodo.
- Las gráficas usan la geometría por tarjeta del diseño original, con las
  mismas alturas y márgenes que la app React.

### Fixed

- **El estado del cargador no se actualizaba.** Las páginas abrían el stream
  de señales con `data-on-load`, atributo que no existe en Datastar (el plugin
  es `data-init`), así que ningún valor en vivo se refrescaba hasta recargar.
  Afectaba al panel, batería, inversores y cargador.
- **El botón de encender/apagar del cargador respondía tarde.** La acción se
  ejecuta en Home Assistant en milisegundos, pero la interfaz esperaba al
  siguiente envío del stream. Ahora la petición espera la confirmación de Home
  Assistant y devuelve el estado nuevo, con aviso inmediato de "Encendiendo…"
  o "Apagando…" mientras tanto.
- Los enlaces `data-attr-*` de Ajustes y Cargador no hacían nada: la sintaxis
  correcta es `data-attr:<atributo>`. `aria-pressed`, `title`, `class` y
  `disabled` no se aplicaban nunca.
- **Fotos del cargador**: las dos tarjetas tienen el mismo alto con cualquier
  foto y se recorta el borde vacío de las imágenes ya subidas (vertical y
  horizontal), en lugar de escalarlas y dejar aire.
- **Cambios de CSS que no se veían**: los estáticos se servían con nombre fijo
  y cinco minutos de caché, así que un cambio tardaba en aparecer. Ahora las
  URLs llevan un hash del contenido y se cachean de forma inmutable.
- El cambio de periodo del histórico reinicia todas las animaciones (antes el
  morph de Datastar reutilizaba los nodos y las barras nuevas salían ya
  crecidas) sin mover el scroll de la página.

## [1.0.0] - 2026-10-22

### Changed

- **El backend está reescrito en Go.** Helios deja de correr sobre Node: ahora
  es un único binario estático de ~12 MB, sin runtime ni `node_modules`, que
  sirve la misma API REST y el mismo SSE. El frontend React no cambia ni una
  línea; el contrato de la API se mantuvo y se verificó campo a campo contra
  Home Assistant antes del corte (SOC de batería, producción por inversor, red,
  energía del cargador, curva del día e histórico).
- **SQLite con driver en Go puro** (`modernc.org/sqlite`), para que el binario
  sea 100% estático y compile para amd64 y arm64 desde CI.
- **Actualizaciones por binario**: `deploy/helios-update.sh` descarga el binario
  y el frontend del release, verifica el sha256 de ambos, sustituye de forma
  atómica y hace *rollback* automático si el servicio no responde tras el
  reinicio.
- El backend Node anterior queda en `server/` como vía de rollback, sin uso en
  producción.

### Added

- Módulo **BYD** portado al backend Go (estado del coche, neumáticos, ubicación,
  programación de carga y acciones: arrancar/parar carga, cierre de ventanas,
  bloqueo, climatización, forzar consulta), con el mismo panel de Ajustes.
- **Caché con single-flight** de las series del día y de las curvas del
  cargador: varias peticiones simultáneas de la misma fecha hacen una sola
  consulta a Home Assistant, y se respeta el TTL del servidor anterior.

### Fixed

- Los estados de las entidades llegaban vacíos cuando Home Assistant enviaba
  `last_updated` como marca de tiempo numérica: el mensaje entero se descartaba
  y el panel mostraba 0 en producción, batería y red.
- Los cambios incrementales de entidades traen solo los atributos que han
  cambiado; al reemplazar el mapa completo se perdían `gridDirection`,
  `stationName` e `inverterOnline`, y el balance de red caía al valor de
  consumo. Ahora se combinan.
- Escrituras concurrentes al WebSocket de Home Assistant: el cliente Go podía
  paniquear y tumbar el proceso cuando coincidían dos consultas. Ahora se
  serializan, con test de regresión.
- El cliente se desconectaba al minuto por falta de *keep-alive*; ahora envía
  pings periódicos y reconecta con backoff.
- `/api/system/info` conserva el contrato que lee la pantalla de Ajustes
  (`node`, `react`, `uptime`, memoria).

## [0.8.28] - 2026-10-22

### Added

- **Desliza entre pestañas en el móvil (#154).** En Inversores y en Cargador
  ya no hace falta acertar en la píldora de arriba: arrastra el dedo a los
  lados y el contenido se desliza con él, con la pestaña siguiente entrando de
  lado mientras arrastras. Al soltar, si has pasado de un cuarto de pantalla se
  cambia; si no, vuelve a su sitio. En los extremos la barra hace tope, así que
  no se sale de rango. El scroll vertical y el gesto de recargar siguen
  funcionando igual.

### Fixed

- **Al volver a la pestaña anterior se ve la tarjeta que viene (#154).** Antes,
  al deslizar de vuelta al primer cargador o inversor, la vista anterior no
  aparecía hasta un segundo gesto; ahora entra de lado junto con el dedo, como
  la ida.

## [0.8.26] - 2026-10-19

### Changed

- **Todo el código pasa a TypeScript (#149).** El servidor ahora está escrito
  en TypeScript estricto y se compila con `tsc` a `dist/` (la app sigue
  arrancando igual, ahora desde el código compilado). Los tests del servidor,
  la landing y el service worker también son TypeScript. Sin cambios
  funcionales para el usuario: la app se ve y comporta igual, con un código
  más robusto detrás.

## [0.8.25] - 2026-10-14

### Added

- **Varios cargadores de coche con pestañas (#146).** La página del cargador
  admite más de un cargador (pared, portátil...) con pestañas para alternar,
  foto propia por cargador con botón para cambiarla, botón de
  encendido/apagado junto al estado y control de la corriente de carga con
  chips de amperaje cuando la entidad configurada lo permite. La energía del
  día, las curvas y el histórico se acumulan por cargador.

### Fixed

- **La curva de carga de hoy se detiene en la hora actual (#145).** Antes se
  dibujaba plana hasta medianoche.
- **Subir la foto del cargador ya no deja la página en blanco (#148).**

## [0.8.18] - 2026-09-19

### Fixed

- **Caducidad deslizante de la sesión (#130).** Antes la sesión caducaba 30 días
  después del login, sin renovación. Ahora, cuando queda menos de la mitad de
  ese plazo, la sesión se extiende y la cookie se re-emite: un usuario activo
  no vuelve a perder la sesión por calendario.

## [0.8.20] - 2026-09-19

### Fixed

- **Caducidad deslizante de la sesión (#130).** La sesión renueva su expiración
  y la cookie al usar la app: un usuario activo no vuelve a perder el login por
  calendario.
- **Relleno de huecos en la curva del día (#124).** Cada inversor puede declarar
  un sensor de respaldo (p. ej. el feed de nube del fabricante): cuando el
  primario no tiene datos para un tramo, la curva se completa con el respaldo
  y se escala al total diario real; la curva se marca como estimada.
- **Hueco de consumo total (#125).** Si todos los medidores de consumo caen a
  la vez, el hueco se rellena con la forma del día anterior, escalada al total
  consolidado de ese día.
- **Cabeceras de caché en la API.** Las respuestas de /api y el shell de la
  app ahora se sirven siempre con no-cache (antes la API podía cachearse por
  heurística del navegador).

### Added

- **Tracker de analítica en la demo pública (#112).** La demo de
  demo.helios.cloudless.club registra visitas en GoatCounter (prefijo /demo).
  Solo existe en el build de la demo: las instalaciones self-hosted no llaman a
  casa.

### Security

- **Dependencias actualizadas (#133).** hono 4.13.8, vitest 4.1.11 y js-yaml
  4.3.2 (transitivo): cierra 6 alertas de Dependabot (1 alta).

## [0.8.21] - 2026-10-03

### Changed

- **Diálogo de actualización más grande (#137).** El diálogo de actualización
  ahora ocupa casi toda la ventana en escritorio, con las notas de la release
  en un área con scroll que crece, cabeceras de secciones en negrita y las
  acciones ancladas abajo. En móvil se mantiene el comportamiento actual.

## [0.8.22] - 2026-10-03

### Fixed

- **Diálogo de actualización ajustado (#139).** El diálogo ya no ocupa casi
  toda la pantalla: unos 800x600 en escritorio con las notas haciendo scroll
  dentro, y la página de fondo ahora se ve claramente difuminada, no solo
  oscurecida.

## [0.8.24] - 2026-10-07

### Changed

- **Scrollable mobile bottom nav (#142).** The mobile bottom nav is now a
  horizontally scrollable row with every section as a direct tab,
  auto-centering the active one. The fixed 4/5-column grid (which depended
  on the charger extension being on) is gone, consistent with the other
  apps in the stack.

## [0.8.23] - 2026-10-03

### Fixed

- **Dependencias con vulnerabilidades conocidas (#141).** brace-expansion (2
  alertas de Dependabot) estaba pineado por overrides a versiones vulnerables;
  ahora va a las parcheadas (1.1.21 / 5.0.12) y nanoid se actualiza por encima
  del aviso GHSA-2v37-7h3g-55p8. npm audit queda limpio; build, lint y los 115
  tests del servidor siguen en verde.

## [Unreleased]

## [0.8.14] - 2026-08-29

### Fixed

- Añade el tracker de Umami a la landing para registrar visitas (#118).

## [0.8.13] - 2026-08-28

### Added

- **Asistente de actualización**: diálogo completo con confirmación, changelog
  de la release, pasos detallados (buscar, descargar, verificar, instalar,
  reiniciar) con barra de progreso y porcentaje. Requiere confirmar la caída
  del servicio antes de aplicar. Recibe el progreso en tiempo real por SSE
  con fallback a polling. (#117)

### Fixed

- **Script de update con progreso fino**: `helios-update.sh` ahora escribe
  `update-progress.json` en cada paso para que el frontend muestre el avance
  detallado en lugar de un spinner genérico. (#117)

## [0.8.12] - 2026-08-28

### Added

- **Histórico ilimitado de curvas**: Helios guarda la curva de cada día en su
  propia base de datos (`day_series`), de modo que las gráficas del histórico
  dejan de depender de la retención (10 días) del recorder de HAOS. Al arrancar
  y en la consolidación nocturna, un backfill idempotente rellena las curvas de
  los días que HAOS aún conserva y, si existe un backup de HAOS previo, también
  los días de esa fuente. Los días sin sensor de potencia de un inversor se
  marcan como curva estimada. (#114)

### Fixed

- **Comprobación de actualizaciones sin rate-limit**: el ribbon y el botón
  "Comprobar actualizaciones" de Ajustes ahora usan el endpoint del servidor
  (`/api/update/status`, con caché de 5 min) en lugar de consultar
  `api.github.com` directamente desde el navegador. Elimina los 403 silenciosos
  por rate-limit en IPs compartidas. (#116)

## [0.8.11] - 2026-08-18

### Added

- **Aviso de batería llena**: nueva alerta push que avisa una vez cuando la
  batería llega al 100 % y se rearma al bajar del 95 % (la misma histéresis
  de 5 puntos que la alerta de batería baja). Severidad normal: respeta las
  horas de silencio y tiene interruptor propio en las preferencias de
  notificaciones de Ajustes. (#104)

## [0.8.10] - 2026-08-15

### Added

- **Deslizamiento entre vistas en móvil**: al cambiar de pestaña con la barra
  inferior, el contenido se desliza en la dirección de la navegación (adelante
  o atrás según el orden del menú). El header y la barra inferior permanecen
  fijos durante la transición. (#93)

### Changed

- **Ajustes en móvil**: el avatar del header (arriba a la derecha) enlaza a
  Ajustes y la barra inferior queda solo con las vistas del dominio; en la
  tablet, el raíl ya no duplica el icono de Ajustes. (#99)

## [0.8.9] - 2026-08-15

### Changed

- **Tema en móvil**: el header móvil usa ahora un único botón sol/luna que
  alterna claro/oscuro, en lugar del selector de tres iconos (auto/claro/oscuro)
  cuyas etiquetas no caben en pantallas pequeñas. La topbar de escritorio
  mantiene el selector completo con etiquetas. (#95)

## [0.8.8] - 2026-08-14

### Added

- **Marco de extensiones**: módulos opcionales por instalación con interruptor
  maestro y por módulo en la misma barra de Ajustes; cada extensión es editable
  (entidades, unidades, sinónimos de estado) tras su icono de config. (#94)
- **Cargador de coche**: nueva vista con estado en vivo (cargando/enchufado/en
  reposo, potencia, sesión, total, temperatura), curva del día e histórico por
  semanas/meses/años con atribución solar (de solar vs red y batería). (#94)
- Helios almacena su propio histórico del cargador en SQLite: el recorder de HA
  solo conserva ~10 días y muchos cargadores locales no exponen estadísticas.
- Cabeceras de caché HTTP: assets inmutables y shell siempre revalidado.

### Fixed

- Corrección de unidades del cargador: divisor de energía configurable
  (contadores en centésimas de kWh) y potencia en W mal etiquetada como kW.
- Atribución solar por curvas reales durante las ventanas de carga (el balance
  diario neto daba 0% solar en cargas de mediodía de días importadores), con
  flag para cargadores en circuito aparte no medido por los medidores de casa.
- La semana del histórico del cargador incluye hoy; el deep-link a /cargador ya
  no redirige al inicio; gráfica con un único eje.

## [0.8.7] - 2026-08-14
## [0.8.7] - 2026-08-14

### Added

- **Pestañas por inversor desde la topología**: vuelven las vistas individuales
  por inversor (eliminadas en #70) pero sin nombres fijos: se generan desde la
  topología (`install.inverters[].name`). (#91)
- **Etiqueta singular/plural en la navegación**: el menú muestra "Inversor" con
  un inversor e "Inversores" con dos o más (sidebar, raíl, título y navegación
  inferior). (#91)

### Fixed

- **Detección por botón de la pestaña comparativa**: el render de las pestañas
  usaba la pestaña activa para decidir si una tecla era "compare", un bug latente
  que afloraba al reintroducir las pestañas individuales. (#91)

## [0.8.6] - 2026-08-13

### Changed

- **Inversores: donut por defecto**: el "Reparto de hoy" de la comparativa abre
  en vista donut en vez de barras (el toggle sigue funcionando en la sesión).
  (#84)
- **Versión en el pie**: el footer muestra la versión real de la app en runtime
  ("Helios · Monitor Solar vX - datos locales vía Home Assistant"). (#86)
- **Flujo de energía más estrecho en pantallas anchas** (≥1280px): el diagrama
  de flujo pasa de 4/12 a 3/12 de ancho y la tarjeta "Producción vs consumo"
  de 8/12 a 9/12, ganando espacio para la gráfica. (#87)

### Fixed

- **Guiones dobles (em/en dash)**: eliminados los `—`/`–` que quedaban en
  varios textos visibles (pie, subtítulo de SOC, "estás al día", banner de
  demo). Nuevo sanitizer `check-dashes` en el lint: el build falla si aparece
  un em/en dash en index.html, el manifest PWA o las traducciones i18n. (#86)

## [0.8.5] - 2026-08-13

### Changed

- **Inversores: solo comparativa**: con 2+ inversores se eliminan las vistas
  individuales por inversor y se muestra directamente la comparativa (sin
  botones de pestaña). (#70)

## [0.8.4] - 2026-08-13

### Changed

- **Favicon transparente**: ahora es un SVG + PNG con canal alpha real, sin
  fondo de color. Sustituye a los dos `.ico` condicionados por el tema que el
  navegador seleccionaba mal (cuadradito negro en tema claro y viceversa).
  El motivo se escaló (1.49→1.65) para llenar el lienzo tocando los bordes. (#76)
- **Logo de la app**: el icono de marca del shell usa el gradiente ámbar de
  marca (igual que el favicon) en vez de `currentColor` (gris/blanco). (#76)
- **Icono de batería por estado**: nuevo helper `batteryIcon(soc, charging)` —
  cargando → `BatteryCharging`, ≥80% → `BatteryFull`, >30% → `BatteryMedium`,
  >20% → `BatteryLow`, ≤20% → `BatteryWarning`. Aplicado al nodo del diagrama
  de flujo, al strip en vivo y a la KPI del dashboard. (#76)

### Fixed

- La tabla accesible de la gráfica del día mostraba su `<caption>`
  ("Producción y consumo por horas") visible en desktop: los caption se
  posicionan fuera de la caja de la tabla, así que el recorte `sr-only` de la
  tabla no los ocultaba. Ahora `sr-only` se aplica al propio caption. (#76)

## [0.8.1] - 2026-08-12

### Fixed

- **Auto-update apply desde la app (issue #69)**: el botón "Actualizar ahora"
  devolvía 500 porque el servicio va sandboxeado (`ProtectSystem=full` +
  `NoNewPrivileges`) y el `execFile` del script heredaba el sandbox. Ahora el
  endpoint escribe un flag en el dir de datos y un unit systemd
  (`helios-update.path`) lanza `helios-update.service` (root) on-demand; el
  front sondea `/api/version` hasta que el build cambia. Nuevo endpoint público
  `GET /api/version` con el `build` del marker.
- **Cache-buster en `checksums.txt`** del script de actualización: la CDN
  servía una copia vieja justo tras publicar → fallaba la verificación sha256.
- **Workflow de release**: `checksums.txt` ahora se genera en un job separado
  que combina ambos arch (antes cada job de la matriz pisaba el del otro y la
  release quedaba con un solo arch).

## [0.8.0] - 2026-08-12

### Changed

- **Iconos lucide para producción, casa y diagrama de flujo (issue #68)**:
  las placas se muestran con el icono `SolarPanel` (antes `Sun`), ámbar
  mientras la instalación produce y gris cuando no (noche/offline). La casa
  del diagrama de flujo pasa a usar el icono `House` de lucide (se elimina el
  SVG dibujado a mano) y su color refleja la fuente dominante que recibe:
  verde si llega más de la batería, roja si más de la red, ámbar si más de la
  fotovoltaica y neutro cuando no hay consumo. El rótulo del nodo de
  fotovoltaica sube por encima del nodo para no tapar los flujos, el diagrama
  se desplaza para aprovechar el lienzo y el cable de fotovoltaica se alarga
  apurando los márgenes superior e inferior.

## [0.7.9] - 2026-08-12

### Added

- **Pull-to-refresh móvil (issue #28)**: al tirar hacia abajo desde el top de
  la página se recarga la vista actual, para recoger un deploy nuevo sin
  cerrar y reabrir la app. Solo actúa cuando `scrollY <= 0` y el gesto es un
  pull vertical desde arriba (umbral 70 px); no interfiere con el overscroll
  nativo ni con las listas con scroll propio, y el escritorio no se ve
  afectado. Patrón portado de Keynest.

## [0.7.8] - 2026-08-12

### Changed

- **Landing: animación de scroll, sensores de batería, espaciado de gráficas
  y footer (issue #57)**: la sección "Mírala respirar" anima sus estadísticas
  al hacer scroll (respeta `prefers-reduced-motion`); el widget de batería
  queda centrado y gana sensores (temperatura y autonomía estimada); las
  gráficas aprovechan el espacio; corrección de copy ("Hecha para mirarla
  todos los días."); el footer se reduce y su cielo nocturno estrellado pasa
  a la sección CTA "El sol no espera". El final de la página se reordena
  (screens → CTA → principios → FAQ → gracias con corazón rojo → footer, con
  separador entre FAQ y gracias) y la transición luz→noche se acelera con una
  curva de fase no lineal.

## [0.7.7] - 2026-08-12

### Changed

- **Ajustes: editor de topología movido a Conexión y datos (issue #45)**: el
  botón admin "Editar topología" (con su estado configurado/no configurado)
  deja la tarjeta Instalación y pasa a la sección Conexión y datos, en la
  misma fila que "Probar conexión" y junto al listado de entidades HAOS que
  la topología resuelve. La tarjeta Instalación queda centrada en el resumen
  de inversores.

## [0.7.6] - 2026-08-12

### Changed

- **Icono de marca redibujado (issue #59)**: el trazado del sol de Helios se
  rehace a partir de una fuente SVG de Inkscape (casi cuadrada, el motivo
  llena el lienzo). Actualizados los masters `logo.svg`/`logo-square.svg`, el
  logo inline de la app (`BrandLogoIcon`) y regenerados todos los assets
  derivados (favicon claro/oscuro 16+32, `favicon-32.png`, PWA 192/512,
  `apple-touch-icon.png` e iconos de tema). El gradiente ámbar se mantiene.

## [0.7.4] - 2026-08-11

### Changed

- **Ajustes → Acerca de**: los cuatro tiles enlazan ahora a su destino
  (GitHub, la web del proyecto, Ko-fi y el Club Cloudless). El README gana
  los badges de web, demo y Ko-fi (EN+ES). #51

## [0.7.3] - 2026-08-11

### Added

- **README: conexión con HAOS documentada (issue #48)**: nueva sección Installation/Instalación — `HAOS_URL` + token de larga duración (`HAOS_TOKEN`, Perfil → Seguridad → Tokens de larga duración) y copia de `.env.example` a `.env`. Corregido el callout que decía que no había editor de topología en la app (existe desde 0.7.2) y alineada la tabla de hoja de ruta con `ROADMAP.md` (Fase 3 hecha, Fase 4 próxima).

## [0.7.1] - 2026-08-11

### Changed

- **Alertas y notificaciones sin marcas de inversor (issue #39)**: los textos de usuario ya no mencionan "Solis"/"Fox"/"Soluna". `computeLive` emite "Inversor offline" y "Datos de producción antiguos"; el catálogo push de `inversor_offline`/`inversor_ok` es genérico y `fox_offline`/`fox_ok` usan el nombre del 2º inversor desde la topología (fallback "secundario"). Textos de UI (curvas, reparto, nota de estimación, batería, footer, tipos de notificación) genéricos.
- **Ajustes → Tu instalación y Footer desde la topología**: tarjetas de inversores, kWp total y placas se construyen con `useInstall()`; el footer resume "N inversores · Batería X kWh" en vez del texto específico de la casa.

## [0.7.0] - 2026-08-11

### Added

- **Topología configurable (Fase 3 del roadmap, issue #37)**: la instalación (inversores, batería, fuente de red, mapeo de sensores de HAOS) ya no está hardcodeada. Nuevo módulo `server/src/install.js` que resuelve la topología desde `install_config` (JSON en kv) con esta prioridad: config del admin > perfil legacy para instalaciones existentes (attrs del scraper + Solis/Fox + batería en español) > perfil genérico para instalaciones nuevas (sin scraper, red por sensores planos, batería opcional).
- **N inversores**: cada uno con sus sensores de potencia/energía y unidad (kW/W). `daily` gana la columna `inverters_kwh` (migración v4, sin tocar las existentes); `solis_kwh`/`fox_kwh` siguen escribiéndose (los 2 primeros inversores) por compatibilidad.
- **Batería con estados en varios idiomas**: `chargingStates`/`dischargingStates` aceptan cualquier cadena (`'Cargando'`, `'charging'`…), ya no depende del español.
- **Grid source configurable**: `grid.mode: 'attrs'` lee la potencia/dirección de los atributos de un sensor HAOS (el scraper Solis es solo un sensor así), `grid.mode: 'sensor'` lee sensores planos (con signo o import/export). `statusAttrsId` (opcional) aporta online/station del inversor, desacoplado del grid. Todo viene de HAOS.
- **`GET /api/install`**: devuelve la topología resuelta + entidades en uso; la UI (Ajustes → Conexión) ya no tiene la lista de entidades hardcodeada.
- **Frontend genérico por topología**: página Inversores con tabs dinámicos (comparativa solo con ≥2), tabla de métricas de N columnas, reparto de N segmentos; Dashboard y DayChart se construyen desde la topología. `useInstall` (hook con caché de módulo).

### Changed

- `solar.js` (live/series/KPIs/backfill) y `alerts.js` guiados por la topología resuelta; `solis`/`fox` se mantienen como alias de los 2 primeros inversores.

## [0.6.2] - 2026-08-09

### Changed

- **`corte_red` desactivado por defecto (issue #19)**: la alerta de corte de red daba falsos críticos porque la firma diferencial no es fiable con los sensores actuales (la pinza del circuito no respaldado está casi siempre a ~0 W por consumo bajo, y el scraper no expone tensión de red ni flag de EPS). Se mantiene `inversor_offline` (apagón total) y `fox_offline`. Para rehabilitarla en el futuro: `install_config.corteRedEnabled = true`; al disparar, el `audit_log` guarda ahora los datos del disparo (gridMag, respaldoKw, noRespaldadaKw, batteryPower, fresco).

### Fixed

- **Versión del server leída del package.json propio (issue #24)**: `index.js` leía `../../app/package.json`, que no existe en el layout plano de deploy (`/opt/helios/{server,public,shared}`) → en una instalación fresca el servidor no arrancaba, y en el CT daba una versión residual (0.5.0). Ahora la versión y el nombre salen del propio `server/package.json` (sincronizado con la app) y la versión de React se lee del frontend con fallback a `''`.
- **Migración del toolchain de build**: Vite 7 → 8 (Rolldown), @vitejs/plugin-react 5 → 6, Tailwind CSS 3 → 4 (config en CSS vía `@theme` + `tw-animate-css`, plugin Vite `@tailwindcss/vite`).
- **React Router 7 → 8.3.0**: imports migrados de `react-router-dom` a `react-router`.
- **Backend**: @hono/node-server 1.x → 2.1.0.

### Fixed

- **Login fallido mostraba "Sesión expirada" (issue #14)**: el manejador global de 401 trataba todo 401 como sesión caída y descartaba el mensaje real. `/api/auth/login` queda excluido del manejador global y `Login.tsx` mapea el 401 al mensaje localizado de credenciales incorrectas.
- **Vulnerabilidad HIGH (CSRF en modo RSC)**: GHSA-qwww-vcr4-c8h2, afectaba a react-router 7.12.0–8.2.0; cerrada con react-router 8.3.0.
- **Backfill con huecos de datos**: un día sin fila de estadísticas en HAOS concentraba el delta del acumulador en el día posterior (varios días de consumo en uno). Ahora el delta se reparte uniformemente entre los días del hueco.
- **SSE: limpieza de clientes zombies**: si el `write` del heartbeat falla (cliente caído sin disparar `onAbort`), el cliente se elimina del set y el intervalo se detiene (antes se quedaba ocupando un slot de `MAX_SSE_CLIENTS`).

## [0.6.0] - 2026-08-01

### Added

- Repo público: ribbon de actualización semanal, releases semver y CSP.
- AdminBar canónica: Actualizaciones → Usuarios → Auditoría, con audit log.

### Changed

- Saneados los datos personales del historial y licencia AGPL-3.0.

## [0.5.0] - 2026-07-30

### Added

- Gestión de usuarios con roles (creación, password, idioma, rol, borrado).
- i18n completo de la app (es/en/zh-CN) con fechas y números localizados.
- Idioma manual sincronizado al perfil y modo 'auto' persistente.
- Iconos de marca duales claro/oscuro (favicon, PWA, logo).
- Multiusuario, cliente HTTP centralizado (401 anti-cascada) y logout por evento.
- Cache TTL + single-flight en statistics de HAOS y validación de config con zod.
- `/health`, límite de clientes SSE, checkpoint WAL horario y paginación en `/api/solar/history`.
- Seguridad: headers HTTP (HSTS, CSP, X-Frame-Options), rate-limit en SQLite, bcrypt para AUTH_PASS, validación zod de entrada, graceful shutdown.
- Ajustes sin mini-nav a todo ancho; sección Seguridad con cambio de contraseña propia.
- Bootstrap del admin inicial desde `.env`.

### Fixed

- Rate-limit bloquea en el 5.º intento fallido.
- Login en instalación fresca sin cuenta admin.
- `login_attempts` creada en el schema (el rate-limit daba 500 sin ella).
- Import de bcrypt que faltaba en el endpoint de cambio de password.
- Flujo inline del logo (currentColor) y redirección a `/` tras login.
