// mock-haos.js - Home Assistant simulado para la demo de Helios.
// Habla el protocolo nativo de HAOS sobre WebSocket (/api/websocket):
//   - auth (access_token) → auth_ok
//   - subscribe_entities → snapshot + updates periódicos
//   - recorder/statistics_during_period → curvas 5-min y histórico diario
// Simula una instalación doméstica: 2 inversores (Solis 4,4 kWp + Fox 2,7 kWp),
// batería 5,12 kWh y grid por scraper (atributos de sensor.solis_scraper).
// Todo determinista por fecha: la misma hora de un día da los mismos valores.
import WebSocket, { WebSocketServer } from 'ws'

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

// Perfil de potencia de cada inversor a lo largo del día (kW), en función de la
// hora decimal y del día del año (más sol en verano).
function daySolarTotal(date) {
  const doy = (Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate()) - Date.UTC(date.getUTCFullYear(), 0, 1)) / 86400000
  const season = Math.cos(TAU * (doy - 172) / 365)
  const base = 32 + 16 * season // 16 kWh (dic) … 48 kWh (jul)
  const noise = sinNoise(daySeed(date.toISOString().slice(0, 10)), 7, 4)
  return clamp(base + noise, 6, 55)
}
function solarCurve(h, maxKw) {
  if (h < 6.5 || h > 21.5) return 0
  const peak = 13.6
  const width = 3.6
  const w = width * (1 + 0.12 * Math.sin((h - 6) / 2))
  let k = Math.exp(-((h - peak) ** 2) / (2 * w * w))
  const clouds = Math.sin(h * 7.3) * 0.08
  return clamp(maxKw * (k + clouds), 0, maxKw * 0.9)
}
function consumptionCurve(h) {
  // Casa: pico mañana, valle tarde, pico noche.
  let v = 0.45
  v += 1.15 * Math.exp(-((h - 8.2) ** 2) / (2 * 1.1 ** 2))
  v += 0.55 * Math.exp(-((h - 14.2) ** 2) / (2 * 1.6 ** 2))
  v += 1.6 * Math.exp(-((h - 21.2) ** 2) / (2 * 1.7 ** 2))
  return clamp(v, 0.25, 3.6)
}
function batteryMode(h) {
  if (h >= 11 && h <= 16.5) return 'Cargando'
  if (h >= 19 && h <= 23.5) return 'Descargando'
  return 'Reposo'
}
function batteryPowerKw(h) {
  const m = batteryMode(h)
  if (m === 'Cargando') return round2(clamp(2.1 - Math.abs(h - 13.5) * 0.18, 0.35, 2.2))
  if (m === 'Descargando') return round2(clamp(1.7 - Math.abs(h - 21) * 0.22, 0.3, 1.8))
  return 0
}
function socAt(h, seed) {
  // 40 % al amanecer → carga a 100 % hacia las 15:30 → descarga hacia ~30-55 % de noche
  if (h <= 6.8) return 42 + sinNoise(seed, 3, 6)
  if (h < 15.5) {
    const t = (h - 6.8) / (15.5 - 6.8)
    return 42 + sinNoise(seed, 3, 6) + 58 * Math.min(1, t * 1.15)
  }
  if (h < 19.5) return 100
  const t = Math.min(1, (h - 19.5) / 4.5)
  const floor = 28 + sinNoise(seed, 5, 10)
  return 100 - (100 - floor) * t
}
function gridAt(h, seed, solisKw, foxKw, consKw, batKw) {
  const production = solisKw + foxKw
  const balance = production - consKw - batKw // + excedente → export, − → import
  if (balance > 0.12) return { mag: round1(balance), dir: 'export' }
  if (balance < -0.12) return { mag: round1(-balance), dir: 'import' }
  return { mag: 0, dir: 'none' }
}
function sunState(h) {
  return h >= 7.1 && h <= 21.2 ? 'above_horizon' : 'below_horizon'
}
function sunAttrs(h) {
  const alt = sunState(h) === 'above_horizon'
    ? 68 * Math.sin(Math.PI * (h - 7.1) / (21.2 - 7.1))
    : -12 + 8 * Math.sin(Math.PI * (h - 21.2) / (24 - 21.2 + 7.1))
  return {
    elevation: round1(alt),
    azimuth: round1(alt > 0 ? (h - 14.1) * 14 : 0),
    next_rising: isoTime(7.1 + (h > 7.1 ? 24 : 0)),
    next_setting: isoTime(21.2 + (h > 21.2 ? 24 : 0)),
  }
}
function isoTime(h) {
  const d = new Date()
  const hh = Math.floor(h) % 24
  const mm = Math.floor((h - Math.floor(h)) * 60)
  d.setHours(hh, mm, 0, 0)
  return d.toISOString()
}
function tempAt(h, seed) {
  return round1(17 + 14 * Math.sin(Math.PI * (h - 6.5) / 14) + sinNoise(seed, 9, 1.5))
}

// ── Contadores de energía (kWh diarios) ─────────────────────────────────────
// Total del día y reparto entre medidores. Determinista por fecha.
function dayEnergy(date) {
  const seed = daySeed(date.toISOString().slice(0, 10))
  const solar = daySolarTotal(date)
  const solis = solar * 0.62
  const fox = solar * 0.38
  const consumption = clamp(16 + sinNoise(seed, 2, 3.5), 9, 24)
  const batCap = 5.12
  const surplus = Math.max(0, solar - consumption)
  const batCharge = clamp(Math.min(surplus, batCap) * 0.98, 0, batCap)
  const batDischarge = clamp(batCharge * 0.92, 0, batCap)
  const gridImport = Math.max(0, consumption - solar - batDischarge + batCharge * 0)
  const gridExport = Math.max(0, solar - consumption - batCharge)
  return {
    solis, fox,
    consumo: consumption,
    consumoRespaldo: round2(consumption * 0.62),
    consumoVivienda: round2(consumption * 0.28),
    consumoAlmacen: round2(consumption * 0.10),
    redImport: round2(gridImport),
    redExport: round2(gridExport),
    batCharge: round2(batCharge),
    batDischarge: round2(batDischarge),
    solisDeep: round2(solar),       // energia_solis_diaria_um = total planta
    foxDeep: round2(fox),           // almacen_pinza_energy_produced_b
  }
}

// Contador acumulado (lifetime) al final de un día concreto.
const lifetimeCache = new Map()
function lifetimeAt(dateStr, entity, endOfDay) {
  const key = dateStr + '|' + entity
  const cached = lifetimeCache.get(key)
  if (cached !== undefined && (cached.dayEnd || endOfDay)) return cached.value
  let value = baselineFor(entity)
  const start = new Date('2022-01-01T00:00:00')
  const end = new Date(dateStr + (endOfDay ? 'T23:59:59' : 'T00:00:00'))
  if (end <= start) return 0
  const d = new Date(start)
  while (d <= end) {
    const e = dayEnergy(d)
    value += totalFor(entity, e)
    d.setDate(d.getDate() + 1)
    if (lifetimeCache.size > 20000) lifetimeCache.clear()
    lifetimeCache.set(d.toISOString().slice(0, 10) + '|' + entity, { value, dayEnd: false })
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
  const solisKw = solarCurve(h, 3.75)                    // 4,4 kWp × 0,85
  const foxKw = solarCurve(h, 2.3)                       // 2,7 kWp × 0,85
  const consKw = consumptionCurve(h)
  const batKw = batteryPowerKw(h)
  const g = gridAt(h, seed, solisKw, foxKw, consKw, batKw)
  const batP = batteryPowerKw(h)
  return {
    solisKw: round2(solisKw),
    foxW: round2(foxKw * 1000),
    batKw: batP,
    batState: batteryMode(h),
    soc: round1(socAt(h, seed)),
    gridMag: g.mag, gridDir: g.dir,
    consRespaldoW: round2(consKw * 0.62 * 1000),
    consViviendaW: round2(consKw * 0.28 * 1000),
    consAlmacenW: round2(consKw * 0.10 * 1000),
    temp: tempAt(h, seed),
    ...batteryDetail(dateStr, h, socAt(h, seed), batP, batteryMode(h)),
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

function fractionOfDay(dateStr) {
  const now = new Date()
  const start = new Date(dateStr + 'T00:00:00')
  const end = new Date(dateStr + 'T23:59:59')
  const span = end.getTime() - start.getTime()
  return clamp((now.getTime() - start.getTime()) / span, 0, 1)
}

function initLive() {
  const dateStr = todayStr()
  const h = hourDecimal()
  const p = powerOf(dateStr, h)
  const seed = daySeed(dateStr)
  const e = dayEnergy(new Date())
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

  // Contadores de hoy: se acumulan con la fracción del día transcurrida.
  for (const ent of TOTAL_ENTITIES) {
    const e2 = dayEnergy(new Date())
    const t0 = lifetimeAt(dateStr, ent, false)
    todayBaseline.set(ent, t0)
    set(ent, round2(t0 + totalFor(ent, e2) * fractionOfDay(dateStr)), { unit_of_measurement: 'kWh', device_class: 'energy' })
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
  const f = fractionOfDay(dateStr)
  for (const [ent, daily] of Object.entries(todayE)) {
    if (live.has(ent)) continue
    const base = todayBaseline.has(ent) ? todayBaseline.get(ent) : 0
    set(ent, round2(base + daily * f), { unit_of_measurement: 'kWh', device_class: 'energy' })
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
  const f = fractionOfDay(dateStr)
  const e = dayEnergy(new Date())
  for (const ent of TOTAL_ENTITIES) {
    const t0 = todayBaseline.get(ent) || 0
    updPow(ent, round2(t0 + totalFor(ent, e) * f))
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
    if (live.has(ent)) updPow(ent, round2(daily * f))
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
  const end = new Date(endTime)
  for (let t = new Date(start); t < end; t.setMinutes(t.getMinutes() + 5)) {
    const dStr = t.toISOString().slice(0, 10)
    const h = t.getHours() + t.getMinutes() / 60
    const p = powerOf(dStr, h)
    const mean = meanFor(id, p)
    if (mean === null) continue
    const row = { start: t.toISOString(), end: new Date(t.getTime() + 5 * 60000).toISOString() }
    for (const ty of types) row[ty] = ty === 'mean' ? mean : mean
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
function dayStats(id, startTime, endTime, types) {
  const rows = []
  const start = new Date(startTime)
  const end = new Date(endTime)
  const today = todayStr()
  const d = new Date(start)
  while (d < end) {
    const dStr = d.toISOString().slice(0, 10)
    const e = dayEnergy(d)
    let state = null
    let sum = null
    if (TOTAL_ENTITIES.includes(id)) {
      const t0 = lifetimeAt(dStr, id, false)
      const daily = totalFor(id, e)
      state = round2(t0 + daily)
      sum = round2(daily)
    } else {
      const map = {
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
      if (!(id in map)) return []
      state = round2(map[id])
      sum = round2(map[id])
    }
    // El estado del contador a las 00:00 del día = cumulative del día ANTERIOR
    if (id === 'sensor.medidor_respaldo_energy' || id === 'sensor.vivienda_medidor_energy' || id === 'sensor.almacen_pinza_energy_a') {
      // state = valor acumulado al final del día (el del día previo es el del dayStats anterior)
    }
    const row = { start: d.toISOString(), end: new Date(d.getTime() + 86400000).toISOString() }
    for (const ty of types) {
      row[ty] = ty === 'state' ? state : ty === 'sum' ? sum : null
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
