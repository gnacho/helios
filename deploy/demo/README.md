# Demo HAOS mock

`mock-haos.js` is the simulated Home Assistant behind the public demo
(demo.helios.cloudless.club). It speaks the HAOS WebSocket protocol
(auth, `subscribe_entities`, `recorder/statistics_during_period`) and models a
home install: Solis 4.4 kWp with a 5.12 kWh battery, Fox 2.7 kWp and grid via
scraper attributes. Values are deterministic per date and hour.

Battery detail sensors for the demo battery page: `sensor.solis_bateria_voltaje`,
`sensor.solis_bateria_temperatura`, `sensor.solis_bateria_ciclos`,
`sensor.solis_bateria_salud`.

Run: `npm install && PORT=8094 TOKEN=demo-token node mock-haos.js`.
On the demo host it runs as `helios-mock.service` from `/opt/helios-mock`.
