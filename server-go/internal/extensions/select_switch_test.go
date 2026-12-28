package extensions

import (
	"testing"
)

func TestApplyActionSelectSwitchUsesConfiguredOptions(t *testing.T) {
	ch := Charger{
		Key:             "main",
		SwitchID:        "select.cargador_control",
		SwitchOnOption:  "Cargar",
		SwitchOffOption: "Parar",
	}

	f := &recordingScheduleHA{fakeHA: newFake()}
	if _, err := ApplyAction(f, ch, "on", nil); err != nil {
		t.Fatalf("on: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0].domain != "select" || f.calls[0].service != "select_option" {
		t.Fatalf("on calls = %+v", f.calls)
	}
	if f.calls[0].data["entity_id"] != ch.SwitchID || f.calls[0].data["option"] != "Cargar" {
		t.Fatalf("on data = %+v", f.calls[0].data)
	}

	f = &recordingScheduleHA{fakeHA: newFake()}
	if _, err := ApplyAction(f, ch, "off", nil); err != nil {
		t.Fatalf("off: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0].data["option"] != "Parar" {
		t.Fatalf("off calls = %+v", f.calls)
	}

	f = &recordingScheduleHA{fakeHA: newFake()}
	if _, err := ApplyAction(f, Charger{Key: "main", SwitchID: ch.SwitchID}, "on", nil); err != ErrChargerNoSwitch {
		t.Fatalf("sin opciones: err = %v (esperado ErrChargerNoSwitch)", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("sin opciones no debe llamar a HA: %+v", f.calls)
	}
}

func TestLiveSelectSwitchStateAndDLB(t *testing.T) {
	ch := Charger{
		Key:             "main",
		SwitchID:        "select.cargador_control",
		SwitchOnOption:  "Cargar",
		SwitchOffOption: "Parar",
		DLB:             true,
	}

	f := newFake()
	f.set("select.cargador_control", "Cargar")
	live := ComputeOneChargerLive(f, ch)
	if live.SwitchOn == nil || !*live.SwitchOn {
		t.Fatalf("Cargar: switchOn = %v", live.SwitchOn)
	}
	if !live.DLB {
		t.Fatal("DLB no viaja en el estado en vivo")
	}

	f.set("select.cargador_control", "Parar")
	live = ComputeOneChargerLive(f, ch)
	if live.SwitchOn == nil || *live.SwitchOn {
		t.Fatalf("Parar: switchOn = %v", live.SwitchOn)
	}

	f.set("select.cargador_control", "Esperando")
	live = ComputeOneChargerLive(f, ch)
	if live.SwitchOn == nil || *live.SwitchOn {
		t.Fatalf("Esperando: switchOn = %v", live.SwitchOn)
	}

	// El switch clásico conserva su lectura on/off.
	f2 := newFake()
	f2.set("switch.cargador", "on")
	live = ComputeOneChargerLive(f2, Charger{Key: "main", SwitchID: "switch.cargador"})
	if live.SwitchOn == nil || !*live.SwitchOn {
		t.Fatalf("switch on: switchOn = %v", live.SwitchOn)
	}
}
