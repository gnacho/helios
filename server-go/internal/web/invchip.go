package web

// invChip is the three-state status pill of an inverter card. Three states,
// not two, because "Home Assistant did not answer" and "the inverter is not
// reporting" are different facts, and merging them was the original bug (#346):
// the pill claimed "Online" for every inverter, even with HA down.
type invChip struct {
	Text string // localized label
	Cls  string // pill classes (background tint + text color)
	Dot  string // dot fill, as an inline-style color value
	Live bool   // pulse the dot (only when actually online)
}

const (
	invChipOnlineCls  = "bg-emerald-500/12 text-emerald-600 dark:text-emerald-400"
	invChipNoDataCls  = "bg-amber-500/12 text-amber-600 dark:text-amber-400"
	invChipOfflineCls = "bg-surface-2 text-muted"
	invDotOnline      = "#10b981" // matches bg-emerald-500
	invDotNoData      = "#f59e0b" // matches bg-amber-500
	invDotOffline     = "var(--text-faint)"
)

// inverterChip resolves the pill for one inverter from the three real signals:
// connected (Home Assistant answered), available (the inverter's power entity
// answered) and inverterOnline (the Solis scraper attribute, true by default
// when no StatusAttrsID is configured). When HA did not answer the pill makes
// no claim; when HA answered but the inverter is silent it reports no data.
func inverterChip(lang string, connected, available, inverterOnline bool) invChip {
	switch {
	case !connected:
		return invChip{Text: T(lang, "dashboard.offline"), Cls: invChipOfflineCls, Dot: invDotOffline}
	case !available || !inverterOnline:
		return invChip{Text: T(lang, "inverter.noData"), Cls: invChipNoDataCls, Dot: invDotNoData}
	default:
		return invChip{Text: T(lang, "common.online"), Cls: invChipOnlineCls, Dot: invDotOnline, Live: true}
	}
}

// inverterStatusChip resolves the pill for the inverter with the given key from
// the dashboard model (the connection and scraper flags are installation-wide).
func inverterStatusChip(lang string, m dashboardModel, key string) invChip {
	connected := m.Live != nil && m.Live.Connected
	online := m.Live != nil && m.Live.InverterOnline
	return inverterChip(lang, connected, inverterLiveAvailable(m, key), online)
}

// inverterLiveAvailable reports whether the inverter with the given key has a
// usable live reading: false when HA is down, the key is unknown, or the power
// entity is unavailable/unknown.
func inverterLiveAvailable(m dashboardModel, key string) bool {
	if m.Live == nil {
		return false
	}
	for _, inv := range m.Live.Inverters {
		if inv.Key == key {
			return inv.Available
		}
	}
	return false
}
