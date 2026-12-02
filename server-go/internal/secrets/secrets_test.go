package secrets

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKey(fill byte) []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = fill
	}
	return key
}

func TestSealOpenRoundTrip(t *testing.T) {
	c, err := New(testKey(1))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const plain = "eyJhbGciOiJIUzI1NiJ9.long-lived-ha-token"
	sealed, err := c.Seal(plain)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if !strings.HasPrefix(sealed, prefix) {
		t.Fatalf("sin prefijo de versión: %q", sealed)
	}
	if strings.Contains(sealed, plain) {
		t.Fatal("el texto cifrado contiene el original")
	}
	got, err := c.Open(sealed)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got != plain {
		t.Fatalf("Open = %q, quiero %q", got, plain)
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	c, _ := New(testKey(2))
	a, err := c.Seal("token")
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Seal("token")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("dos cifrados del mismo texto son iguales: nonce reutilizado")
	}
}

func TestOpenTamperedFails(t *testing.T) {
	c, _ := New(testKey(3))
	sealed, err := c.Seal("token")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, prefix))
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xff
	tampered := prefix + base64.StdEncoding.EncodeToString(raw)
	if _, err := c.Open(tampered); err == nil {
		t.Fatal("un texto manipulado se ha descifrado")
	}
}

func TestOpenWrongKeyFails(t *testing.T) {
	a, _ := New(testKey(4))
	b, _ := New(testKey(5))
	sealed, err := a.Seal("token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(sealed); err == nil {
		t.Fatal("otra clave ha descifrado el texto")
	}
}

func TestOpenEmptyAndBadFormat(t *testing.T) {
	c, _ := New(testKey(6))
	if got, err := c.Open(""); err != nil || got != "" {
		t.Fatalf("Open(\"\") = %q, %v", got, err)
	}
	if _, err := c.Open("token-en-claro"); err == nil {
		t.Fatal("un texto sin prefijo se ha aceptado")
	}
	if _, err := c.Open("v1:@@@"); err == nil {
		t.Fatal("un base64 inválido se ha aceptado")
	}
}

func TestNewRejectsBadKeyLength(t *testing.T) {
	if _, err := New([]byte("corta")); err == nil {
		t.Fatal("se ha aceptado una clave de longitud incorrecta")
	}
}

func TestLoadOrCreatePersistsKeyFile(t *testing.T) {
	t.Setenv(EnvKey, "")
	dir := t.TempDir()

	c1, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	path := filepath.Join(dir, keyFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("no se ha escrito la clave: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("permisos %o, quiero 0600", mode)
	}

	c2, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("segunda carga: %v", err)
	}
	sealed, err := c1.Seal("token")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c2.Open(sealed); err != nil || got != "token" {
		t.Fatalf("la clave no se ha reutilizado: %q, %v", got, err)
	}
}

func TestLoadOrCreateEnvWins(t *testing.T) {
	dir := t.TempDir()
	encoded := base64.StdEncoding.EncodeToString(testKey(9))
	t.Setenv(EnvKey, encoded)

	c, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatalf("LoadOrCreate: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, keyFile)); !os.IsNotExist(err) {
		t.Fatal("se ha creado el fichero de clave aunque había variable de entorno")
	}
	sealed, _ := c.Seal("token")
	other, _ := New(testKey(9))
	if got, err := other.Open(sealed); err != nil || got != "token" {
		t.Fatalf("la clave del entorno no se ha usado: %q, %v", got, err)
	}
}
