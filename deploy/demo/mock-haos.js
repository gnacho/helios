// mock-haos.js - Home Assistant simulado para la demo de Helios.
// Habla el protocolo nativo de HAOS sobre WebSocket (/api/websocket):
//   - auth (access_token) → auth_ok
//   - subscribe_entities → snapshot + updates periódicos
//   - recorder/statistics_during_period → curvas 5-min y histórico diario
// Simula una instalación doméstica: 2 inversores (Solis 4,4 kWp + Fox 2,7 kWp),
// batería 5,12 kWh y grid por scraper (atributos de sensor.solis_scraper).
// Todo determinista por fecha: la misma hora de un día da los mismos valores.
import WebSocket, { WebSocketServer } from 'ws'

// La demo se ve en hora de Madrid: el reloj del mock tiene que ser el mismo,
// aunque el contenedor esté en UTC (#417). Node relee TZ al asignarla.
process.env.TZ = process.env.TZ || 'Europe/Madrid'

const PORT = Number(process.env.PORT || 8094)
const TOKEN = process.env.TOKEN || 'demo-token'
const TICK_MS = Number(process.env.TICK_MS || 5000)

// ── Utilidades deterministas ────────────────────────────────────────────────
const TAU = Math.PI * 2
function sinNoise(seed, phase, amp) {
  const x = Math.sin(seed * 127.1 + phase * 311.7) * 43758.5453
  return (x - Math.floor(x) - 0.5) * 2 * amp
}
function clamp(v, lo, hi) { return Math.min(hi, Math.max(lo, v)) }
function round2(v) { return Math.round(v * 100) / 100 }
function round1(v) { return Math.round(v * 10) / 10 }
function daySeed(dateStr) {
  let h = 0
  for (let i = 0; i < dateStr.length; i++) h = (h * 31 + dateStr.charCodeAt(i)) >>> 0
  return h
}

// ── Modelo del día (#417) ───────────────────────────────────────────────────
// Una sola simulación por día en tramos de 5 min alimenta los estados en vivo,
// las estadísticas de 5 min y los totales diarios, así que todo cuadra: el SOC
// sale de integrar la potencia de la batería y la red es lo que falta o sobra.
const SLOTS = 288
const DT = 5 / 60 // h
const BAT_KWH = 5.12
const BAT_MIN = 20 // % reserva
const BAT_MAX_KW = 2.6
const PV_PEAK_KW = 6.0 // 4,4 + 2,7 kWp × 0,85
const SOLIS_SHARE = 0.62

function ymd(d) {
  return d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0')
}
function prevDay(dateStr) {
  const d = new Date(dateStr + 'T12:00:00')
  d.setDate(d.getDate() - 1)
  return ymd(d)
}
function seasonOf(dateStr) {
  const d = new Date(dateStr + 'T12:00:00')
  const doy = (d - new Date(d.getFullYear(), 0, 1)) / 86400000
  return Math.cos(TAU * (doy - 172) / 365) // 1 en junio, -1 en diciembre
}
// Salida y puesta del sol aproximadas para Madrid (hora local).
function sunTimes(dateStr) {
  const s = seasonOf(dateStr)
  return { rise: 7.65 - 0.8 * s, set: 19.95 + 1.85 * s }
}
function daySolarTotal(dateStr) {
  const seed = daySeed(dateStr)
  const base = 30 + 15 * seasonOf(dateStr) // ~15 kWh (dic) … ~45 kWh (jul)
  // Uno de cada cuatro días, más o menos, viene nublado.
  const cloudy = sinNoise(seed, 11, 1) > 0.5 ? 0.3 + 0.15 * (sinNoise(seed, 13, 1) + 1) / 2 : 1
  return clamp((base + sinNoise(seed, 7, 4)) * cloudy, 3, 52)
}
function dayConsumptionTotal(dateStr) {
  return clamp(12 + sinNoise(daySeed(dateStr), 2, 3), 7, 20)
}
function solarShape(h, rise, set) {
  if (h <= rise || h >= set) return 0
  return Math.sin(Math.PI * (h - rise) / (set - rise)) ** 1.6
}
function consumptionShape(h) {
  // Casa: pico mañana, valle tarde, pico noche.
  let v = 0.45
  v += 1.15 * Math.exp(-((h - 8.2) ** 2) / (2 * 1.1 ** 2))
  v += 0.55 * Math.exp(-((h - 14.2) ** 2) / (2 * 1.6 ** 2))
  v += 1.6 * Math.exp(-((h - 21.2) ** 2) / (2 * 1.7 ** 2))
  return v
}

const simCache = new Map()
// simulateDay(dateStr) → { slots: [{solar, solis, fox, cons, bat, soc, grid}], startSoc, endSoc }
// bat > 0 carga, < 0 descarga (kW); grid > 0 importa, < 0 exporta (kW);
// soc es el estado al principio del tramo. El SOC inicial es el final del día
// anterior (simulado a su vez desde un 45 %), para que los días encadenen.
function simulateDay(dateStr, startSoc) {
  const key = dateStr + '|' + (startSoc ?? '')
  const hit = simCache.get(key)
  if (hit) return hit
  if (startSoc === undefined) startSoc = simulateDay(prevDay(dateStr), 45).endSoc
  const seed = daySeed(dateStr)
  const { rise, set } = sunTimes(dateStr)
  const solarKwh = daySolarTotal(dateStr)
  const consKwh = dayConsumptionTotal(dateStr)
  let solarNorm = 0
  let consNorm = 0
  for (let i = 0; i < SLOTS; i++) {
    const h = (i + 0.5) * DT
    solarNorm += solarShape(h, rise, set) * DT
    consNorm += consumptionShape(h) * DT
  }
  const slots = []
  let soc = startSoc
  for (let i = 0; i < SLOTS; i++) {
    const h = (i + 0.5) * DT
    // Nubes suaves: atenúan, no suben de la curva.
    const cloud = 1 - 0.35 * Math.max(0, Math.sin(h * 2.1 + seed % 7) * Math.sin(h * 0.9 + seed % 5))
    const solar = Math.min(PV_PEAK_KW, solarShape(h, rise, set) / solarNorm * solarKwh * cloud)
    const cons = consumptionShape(h) / consNorm * consKwh * (1 + sinNoise(seed + i, 1, 0.08))
    const surplus = solar - cons
    let bat = 0
    if (surplus > 0.05) {
      const room = (100 - soc) / 100 * BAT_KWH / DT / 0.95
      bat = Math.min(surplus, BAT_MAX_KW, room)
      soc += bat * DT * 0.95 / BAT_KWH * 100
    } else if (surplus < -0.05) {
      const avail = (soc - BAT_MIN) / 100 * BAT_KWH / DT
      bat = -Math.min(-surplus, BAT_MAX_KW, Math.max(0, avail))
      soc += bat * DT / BAT_KWH * 100
    }
    soc = clamp(soc, 0, 100)
    const prevSoc = slots.length ? slots[slots.length - 1].socEnd : startSoc
    slots.push({
      solar, solis: solar * SOLIS_SHARE, fox: solar * (1 - SOLIS_SHARE),
      cons, bat, soc: prevSoc, socEnd: soc, grid: cons - solar + bat,
    })
  }
  const out = { slots, startSoc, endSoc: soc }
  if (simCache.size > 64) simCache.clear()
  simCache.set(key, out)
  return out
}
function slotAt(dateStr, h) {
  const sim = simulateDay(dateStr)
  return sim.slots[clamp(Math.floor(h / DT), 0, SLOTS - 1)]
}
function batteryModeOf(batKw) {
  if (batKw > 0.05) return 'Cargando'
  if (batKw < -0.05) return 'Descargando'
  return 'Reposo'
}
function sunState(h, dateStr = todayStr()) {
  const { rise, set } = sunTimes(dateStr)
  return h >= rise && h <= set ? 'above_horizon' : 'below_horizon'
}
function sunAttrs(h, dateStr = todayStr()) {
  const { rise, set } = sunTimes(dateStr)
  const noon = (rise + set) / 2
  const maxAlt = 47 + 23 * seasonOf(dateStr)
  const alt = sunState(h, dateStr) === 'above_horizon'
    ? maxAlt * Math.sin(Math.PI * (h - rise) / (set - rise))
    : -12
  return {
    elevation: round1(alt),
    azimuth: round1(alt > 0 ? 180 + (h - noon) * 15 : 0),
    next_rising: isoTime(rise + (h > rise ? 24 : 0)),
    next_setting: isoTime(set + (h > set ? 24 : 0)),
  }
}
function isoTime(h) {
  const d = new Date()
  d.setHours(0, 0, 0, 0)
  return new Date(d.getTime() + h * 3600000).toISOString()
}
function tempAt(h, seed) {
  return round1(9 + 7 * Math.sin(Math.PI * (h - 8) / 12) + sinNoise(seed, 9, 1.5))
}

// ── Contadores de energía (kWh) ─────────────────────────────────────────────
// Energía del día hasta la hora h (24 = día completo), integrada de la misma
// simulación que las curvas.
const energyCache = new Map()
function dayEnergy(date, uptoH = 24) {
  const dateStr = typeof date === 'string' ? date : ymd(date)
  const full = uptoH >= 24
  if (full && energyCache.has(dateStr)) return energyCache.get(dateStr)
  const n = clamp(Math.floor(uptoH / DT + 1e-6), 0, SLOTS)
  let solis = 0, fox = 0, cons = 0, imp = 0, exp = 0, chg = 0, dis = 0
  const { slots } = simulateDay(dateStr)
  for (let i = 0; i < n; i++) {
    const x = slots[i]
    solis += x.solis * DT; fox += x.fox * DT; cons += x.cons * DT
    if (x.grid > 0) imp += x.grid * DT; else exp -= x.grid * DT
    if (x.bat > 0) chg += x.bat * DT; else dis -= x.bat * DT
  }
  const e = {
    solis, fox,
    consumo: round2(cons),
    consumoRespaldo: round2(cons * 0.62),
    consumoVivienda: round2(cons * 0.28),
    consumoAlmacen: round2(cons * 0.10),
    redImport: round2(imp),
    redExport: round2(exp),
    batCharge: round2(chg),
    batDischarge: round2(dis),
    solisDeep: round2(solis),       // energia_solis_diaria_um (tope del Solis en la demo: 35 kWh)
    foxDeep: round2(fox),           // almacen_pinza_energy_produced_b
  }
  if (full) {
    if (energyCache.size > 5000) energyCache.clear()
    energyCache.set(dateStr, e)
  }
  return e
}
function nowEnergy() {
  return dayEnergy(todayStr(), hourDecimal())
}

// Contador acumulado (lifetime) al final de un día concreto.
const lifetimeCache = new Map()
// Valor del contador a las 00:00 de dateStr (o a las 24:00 con endOfDay):
// base de 2022 + energía de todos los días ANTERIORES (#417: antes contaba
// también el propio día y la caché daba otro valor, así que las diferencias
// diarias no cuadraban con el contador del día).
function lifetimeAt(dateStr, entity, endOfDay) {
  const startOfDay = lifetimeStart(dateStr, entity)
  return endOfDay ? startOfDay + energyOf(entity, dayEnergy(dateStr)) : startOfDay
}
function lifetimeStart(dateStr, entity) {
  const key = dateStr + '|' + entity
  const cached = lifetimeCache.get(key)
  if (cached !== undefined) return cached
  if (dateStr <= '2022-01-01') return baselineFor(entity)
  // Busca hacia atrás el último día en caché y avanza desde ahí.
  const d = new Date(dateStr + 'T12:00:00')
  const pending = []
  let value
  for (;;) {
    d.setDate(d.getDate() - 1)
    const ds = ymd(d)
    pending.push(ds)
    const c = lifetimeCache.get(ds + '|' + entity)
    if (c !== undefined) { value = c; pending.pop(); pending.push(ds); break }
    if (ds <= '2022-01-01') { value = baselineFor(entity); break }
  }
  // pending va de más reciente a más antiguo; el último ya está resuelto en value
  // como inicio de ese día. Sumar cada día para obtener el inicio del siguiente.
  for (let k = pending.length - 1; k >= 0; k--) {
    value += energyOf(entity, dayEnergy(pending[k]))
    const next = k > 0 ? pending[k - 1] : dateStr
    if (lifetimeCache.size > 40000) lifetimeCache.clear()
    lifetimeCache.set(next + '|' + entity, value)
  }
  return value
}
function baselineFor(entity) {
  // Contador instalado el 1-ene-2022: valor inicial distinto por entidad.
  const bases = {
    'sensor.energia_solis_diaria_um': 3120,
    'sensor.almacen_pinza_energy_produced_b': 1890,
    'sensor.medidor_respaldo_energy': 8420,
    'sensor.vivienda_medidor_energy': 3960,
    'sensor.almacen_pinza_energy_a': 1410,
  }
  return bases[entity] || 0
}
// Energía del día (hasta donde llegue e) que acumula cada contador.
function energyOf(id, e) {
  if (TOTAL_ENTITIES.includes(id)) return totalFor(id, e)
  switch (id) {
    case 'sensor.solis_energia_hoy': return e.solis
    case 'sensor.energia_fox_diaria': return e.fox
    case 'sensor.energia_red_importada_solis': return e.redImport
    case 'sensor.energia_red_exportada_solis': return e.redExport
    case 'sensor.energia_bateria_carga_diaria': return e.batCharge
    case 'sensor.energia_bateria_descarga_diaria': return e.batDischarge
    case 'sensor.consumo_total_diario': return e.consumo
    default: return null
  }
}
function totalFor(entity, e) {
  switch (entity) {
    case 'sensor.energia_solis_diaria_um': return e.solisDeep
    case 'sensor.almacen_pinza_energy_produced_b': return e.foxDeep
    case 'sensor.medidor_respaldo_energy': return e.consumoRespaldo
    case 'sensor.vivienda_medidor_energy': return e.consumoVivienda
    case 'sensor.almacen_pinza_energy_a': return e.consumoAlmacen
    default: return 0
  }
}
const TOTAL_ENTITIES = Object.keys({
  'sensor.energia_solis_diaria_um': 1, 'sensor.almacen_pinza_energy_produced_b': 1,
  'sensor.medidor_respaldo_energy': 1, 'sensor.vivienda_medidor_energy': 1,
  'sensor.almacen_pinza_energy_a': 1,
})

// ── Entidades en vivo ───────────────────────────────────────────────────────
// Estados simulados con memoria (los contadores acumulan a lo largo del día).
const live = new Map() // entity_id → { state, attributes }
const todayBaseline = new Map() // entity → valor contador a 00:00 de hoy

function powerOf(dateStr, h) {
  const seed = daySeed(dateStr)
  const x = slotAt(dateStr, h)
  // Helios lee la potencia como magnitud y saca la dirección del estado (live)
  // o de la variación del SOC (series): nunca negativa (#417).
  const batKw = round2(Math.abs(x.bat))
  const soc = x.soc + (x.socEnd - x.soc) * ((h / DT) % 1)
  const g = x.grid
  return {
    solisKw: round2(x.solis),
    foxW: round2(x.fox * 1000),
    batKw,
    batState: batteryModeOf(x.bat),
    soc: round1(soc),
    gridMag: Math.abs(g) > 0.12 ? round1(Math.abs(g)) : 0,
    gridDir: g > 0.12 ? 'import' : g < -0.12 ? 'export' : 'none',
    consRespaldoW: round2(x.cons * 0.62 * 1000),
    consViviendaW: round2(x.cons * 0.28 * 1000),
    consAlmacenW: round2(x.cons * 0.10 * 1000),
    temp: tempAt(h, seed),
    ...batteryDetail(dateStr, h, soc, x.bat, batteryModeOf(x.bat)),
  }
}

// Detalle de la batería (#341, #409): tensión del banco de 48 V (sigue al SOC
// y sube al cargar, baja al descargar), temperatura de celda, ciclos y salud.
function batteryDetail(dateStr, h, soc, batKw, mode) {
  const sign = mode === 'Cargando' ? 1 : mode === 'Descargando' ? -1 : 0
  const volt = 49.8 + soc * 0.048 + sign * Math.abs(batKw) * 0.35
  const days = Math.floor((Date.parse(dateStr) - Date.parse('2025-04-01')) / 86400000)
  return {
    batVolt: round1(clamp(volt, 48, 56)),
    batTemp: round1(19 + 3 * Math.sin(TAU * (h - 9) / 24) + Math.abs(batKw) * 1.5),
    batCycles: 12 + Math.floor(days * 0.8),
    batHealth: round1(clamp(99.5 - days * 0.004, 90, 100)),
  }
}

function initLive() {
  const dateStr = todayStr()
  const h = hourDecimal()
  const p = powerOf(dateStr, h)
  const seed = daySeed(dateStr)
  const e = nowEnergy()
  live.clear()
  const set = (id, state, attributes = {}) => {
    const lu = new Date().toISOString()
    live.set(id, { state, attributes: { ...attributes, friendly_name: id }, lastUpdated: lu, lu })
  }
  set('sensor.solis_potencia_actual', p.solisKw, { unit_of_measurement: 'kW', device_class: 'power' })
  set('sensor.almacen_pinza_power_b', p.foxW, { unit_of_measurement: 'W', device_class: 'power' })
  set('sensor.solis_bateria_potencia', p.batKw, { unit_of_measurement: 'kW', device_class: 'power' })
  set('sensor.solis_bateria_estado', p.batState, {})
  set('sensor.solis_bateria_soc', p.soc, { unit_of_measurement: '%', device_class: 'battery' })
  set('sensor.solis_bateria_voltaje', p.batVolt, { unit_of_measurement: 'V', device_class: 'voltage' })
  set('sensor.solis_bateria_temperatura', p.batTemp, { unit_of_measurement: '°C', device_class: 'temperature' })
  set('sensor.solis_bateria_ciclos', p.batCycles, {})
  set('sensor.solis_bateria_salud', p.batHealth, { unit_of_measurement: '%' })
  set('sensor.medidor_respaldo_power', p.consRespaldoW, { unit_of_measurement: 'W', device_class: 'power' })
  set('sensor.vivienda_medidor_power', p.consViviendaW, { unit_of_measurement: 'W', device_class: 'power' })
  set('sensor.almacen_pinza_power_a', p.consAlmacenW, { unit_of_measurement: 'W', device_class: 'power' })
  const upd = new Date(Date.now() - 30 * 1000).toISOString()
  set('sensor.solis_scraper', 'online', {
    currentGridPower: p.gridMag, gridDirection: p.gridDir, inverterOnline: 1,
    stationName: 'Casa Domatix', lastUpdate: upd,
  })
  set('sun.sun', sunState(h), sunAttrs(h))
  set('weather.forecast_casa', h >= 7 && h <= 21 ? 'despejado' : 'despejado', {
    temperature: p.temp, forecast: [{ datetime: new Date().toISOString(), condition: 'clear', temperature: p.temp }],
  })
  set('sensor.sensor_temp_ext_temperature', p.temp, { unit_of_measurement: '°C', device_class: 'temperature' })

  // Contadores de hoy: lo integrado por la simulación hasta ahora.
  for (const ent of TOTAL_ENTITIES) {
    const t0 = lifetimeAt(dateStr, ent, false)
    todayBaseline.set(ent, t0)
    set(ent, round2(t0 + totalFor(ent, e)), { unit_of_measurement: 'kWh', device_class: 'energy' })
  }
  // Contadores diarios con hora (acumulan desde 00:00 de hoy)
  const todayE = {
    'sensor.solis_energia_hoy': e.solis,
    'sensor.energia_fox_diaria': e.fox,
    'sensor.energia_red_importada_solis': e.redImport,
    'sensor.energia_red_exportada_solis': e.redExport,
    'sensor.energia_bateria_carga_diaria': e.batCharge,
    'sensor.energia_bateria_descarga_diaria': e.batDischarge,
    'sensor.consumo_total_diario': e.consumo,
    'sensor.medidor_respaldo_energy': e.consumoRespaldo,
    'sensor.vivienda_medidor_energy': e.consumoVivienda,
    'sensor.almacen_pinza_energy_a': e.consumoAlmacen,
  }
  for (const [ent, daily] of Object.entries(todayE)) {
    if (live.has(ent)) continue
    const base = todayBaseline.has(ent) ? todayBaseline.get(ent) : 0
    set(ent, round2(base + daily), { unit_of_measurement: 'kWh', device_class: 'energy' })
  }
}

function tickLive() {
  const dateStr = todayStr()
  const h = hourDecimal()
  const p = powerOf(dateStr, h)
  const diffs = {}
  const upd = new Date().toISOString()
  const updPow = (id, state) => {
    const cur = live.get(id)
    if (!cur || cur.state !== state) diffs[id] = { '+': { s: state, lu: upd } }
  }
  updPow('sensor.solis_potencia_actual', p.solisKw)
  updPow('sensor.almacen_pinza_power_b', p.foxW)
  updPow('sensor.solis_bateria_potencia', p.batKw)
  updPow('sensor.solis_bateria_estado', p.batState)
  updPow('sensor.solis_bateria_soc', p.soc)
  updPow('sensor.solis_bateria_voltaje', p.batVolt)
  updPow('sensor.solis_bateria_temperatura', p.batTemp)
  updPow('sensor.solis_bateria_ciclos', p.batCycles)
  updPow('sensor.solis_bateria_salud', p.batHealth)
  updPow('sensor.medidor_respaldo_power', p.consRespaldoW)
  updPow('sensor.vivienda_medidor_power', p.consViviendaW)
  updPow('sensor.almacen_pinza_power_a', p.consAlmacenW)
  const scraper = live.get('sensor.solis_scraper')
  if (scraper && (scraper.attributes.currentGridPower !== p.gridMag || scraper.attributes.gridDirection !== p.gridDir)) {
    diffs['sensor.solis_scraper'] = { '+': { a: { currentGridPower: p.gridMag, gridDirection: p.gridDir, stationName: 'Casa Domatix', inverterOnline: 1, lastUpdate: upd } } }
  }
  const temp = live.get('sensor.sensor_temp_ext_temperature')
  if (temp && temp.state !== p.temp) {
    diffs['sensor.sensor_temp_ext_temperature'] = { '+': { s: p.temp, lu: upd } }
    diffs['weather.forecast_casa'] = { '+': { a: { temperature: p.temp } } }
  }
  const sunS = sunState(h)
  if (live.get('sun.sun')?.state !== sunS) {
    diffs['sun.sun'] = { '+': { s: sunS, a: sunAttrs(h), lu: upd } }
  }
  // Contadores acumulando
  const e = nowEnergy()
  for (const ent of TOTAL_ENTITIES) {
    const t0 = todayBaseline.get(ent) || 0
    updPow(ent, round2(t0 + totalFor(ent, e)))
  }
  const todayE = {
    'sensor.solis_energia_hoy': e.solis,
    'sensor.energia_fox_diaria': e.fox,
    'sensor.energia_red_importada_solis': e.redImport,
    'sensor.energia_red_exportada_solis': e.redExport,
    'sensor.energia_bateria_carga_diaria': e.batCharge,
    'sensor.energia_bateria_descarga_diaria': e.batDischarge,
    'sensor.consumo_total_diario': e.consumo,
  }
  for (const [ent, daily] of Object.entries(todayE)) {
    if (live.has(ent)) updPow(ent, round2(daily))
  }
  return diffs
}

// ── Estadísticas ────────────────────────────────────────────────────────────
function statsFor(id, startTime, endTime, period, types) {
  if (period === 'day') {
    return dayStats(id, startTime, endTime, types)
  }
  // period === '5minute' (o cualquiera): medias por bucket de 5 min
  const rows = []
  const start = new Date(startTime)
  // Nunca horas que aún no han llegado (#417).
  const end = new Date(Math.min(new Date(endTime).getTime(), Date.now()))
  for (let t = new Date(start); t < end; t.setMinutes(t.getMinutes() + 5)) {
    const dStr = ymd(t)
    const h = t.getHours() + t.getMinutes() / 60
    const p = powerOf(dStr, h)
    const mean = meanFor(id, p)
    // Contadores: suma acumulada al final del bucket, como HA (#417).
    const e = energyOf(id, dayEnergy(dStr, h + 5 / 60))
    if (mean === null && e === null) continue
    const cum = e === null ? null : round2(lifetimeAt(dStr, id, false) + e)
    const row = { start: t.toISOString(), end: new Date(t.getTime() + 5 * 60000).toISOString() }
    for (const ty of types) row[ty] = ty === 'mean' ? mean : ty === 'sum' ? cum : (cum ?? mean)
    rows.push(row)
  }
  return rows
}
function meanFor(id, p) {
  switch (id) {
    case 'sensor.solis_potencia_actual': return p.solisKw
    case 'sensor.almacen_pinza_power_b': return p.foxW
    case 'sensor.solis_bateria_potencia': return p.batKw
    case 'sensor.solis_bateria_soc': return p.soc
    case 'sensor.medidor_respaldo_power': return p.consRespaldoW
    case 'sensor.vivienda_medidor_power': return p.consViviendaW
    case 'sensor.almacen_pinza_power_a': return p.consAlmacenW
    default: return null
  }
}
// Estadística diaria como la de HA: state = lectura del sensor al cerrar el día
// (acumulado de por vida o contador del día, según la entidad) y sum = suma
// acumulada creciente, de la que Helios saca cada día por diferencia (#417).
function dayStats(id, startTime, endTime, types) {
  const rows = []
  const start = new Date(startTime)
  const end = new Date(endTime)
  const today = todayStr()
  const d = new Date(start)
  while (d < end) {
    const dStr = ymd(d)
    if (dStr > today) break
    const e = dStr === today ? nowEnergy() : dayEnergy(dStr)
    const daily = energyOf(id, e)
    if (daily === null) return []
    const cum = round2(lifetimeAt(dStr, id, false) + daily)
    const state = TOTAL_ENTITIES.includes(id) ? cum : round2(daily)
    const row = { start: d.toISOString(), end: new Date(d.getTime() + 86400000).toISOString() }
    for (const ty of types) {
      row[ty] = ty === 'state' ? state : ty === 'sum' ? cum : null
    }
    rows.push(row)
    d.setDate(d.getDate() + 1)
  }
  return rows
}

// ── Utilidades de fecha ─────────────────────────────────────────────────────
function todayStr() {
  const d = new Date()
  return d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0')
}
function hourDecimal() {
  const d = new Date()
  return d.getHours() + d.getMinutes() / 60 + d.getSeconds() / 3600
}

// ── Servidor WebSocket ──────────────────────────────────────────────────────
const wss = new WebSocketServer({ port: PORT })
initLive()
setInterval(() => {
  const diffs = tickLive()
  if (Object.keys(diffs).length === 0) return
  for (const client of wss.clients) {
    if (client.readyState !== WebSocket.OPEN) continue
    client.send(JSON.stringify({ id: client.subId, type: 'event', event: { c: diffs } }))
  }
}, TICK_MS)

wss.on('connection', (ws) => {
  ws.send(JSON.stringify({ type: 'auth_required' }))
  let authed = false
  ws.on('message', (raw) => {
    let msg
    try { msg = JSON.parse(raw.toString()) } catch { return }
    if (!authed) {
      if (msg.type === 'auth') {
        if (msg.access_token === TOKEN) {
          authed = true
          ws.send(JSON.stringify({ type: 'auth_ok', ha_version: '2026.8.1' }))
        } else {
          ws.send(JSON.stringify({ type: 'auth_invalid', message: 'Invalid access token' }))
          ws.close()
        }
      } else {
        ws.send(JSON.stringify({ type: 'auth_required' }))
      }
      return
    }
    if (msg.type === 'subscribe_entities') {
      ws.subId = msg.id
      const snap = {}
      for (const id of msg.entity_ids || []) {
        const e = live.get(id)
        if (!e) continue
        snap[id] = { s: e.state, a: e.attributes, lu: e.lastUpdated }
      }
      ws.send(JSON.stringify({ id: msg.id, type: 'event', event: { a: snap } }))
      return
    }
    if (msg.type === 'recorder/statistics_during_period') {
      try {
        const result = {}
        for (const id of msg.statistic_ids || []) {
          const rows = statsFor(id, msg.start_time, msg.end_time, msg.period || '5minute', msg.types || ['mean'])
          if (rows.length) result[id] = rows
        }
        ws.send(JSON.stringify({ id: msg.id, type: 'result', success: true, result }))
      } catch (err) {
        ws.send(JSON.stringify({ id: msg.id, type: 'result', success: false, error: { code: 'unknown_error', message: err.message } }))
      }
      return
    }
    // ping / otro RPC sin respuesta
    ws.send(JSON.stringify({ id: msg.id, type: 'result', success: true, result: null }))
  })
})

console.log(`[mock-haos] escuchando en :${PORT} (token: ${TOKEN === 'demo-token' ? 'demo-token' : 'configurado'})`)
