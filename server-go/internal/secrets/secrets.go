// Package secrets cifra en reposo los datos sensibles que Helios guarda en su
// base de datos, hoy el token de Home Assistant de cada sitio.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// prefix identifica el formato del texto cifrado y permite rotarlo en el
	// futuro sin ambigüedad.
	prefix = "v1:"
	// keyFile es el nombre del fichero de clave cuando no se define
	// HELIOS_SECRETS_KEY.
	keyFile = "secrets.key"
	// EnvKey es la variable de entorno con la clave en base64 estándar.
	EnvKey = "HELIOS_SECRETS_KEY"
)

var (
	// ErrNoKey indica que faltan la variable de entorno y el fichero de clave.
	ErrNoKey = errors.New("secrets: falta " + EnvKey + " y el fichero de clave")
	// ErrBadFormat indica un texto cifrado que no sigue el formato esperado.
	ErrBadFormat = errors.New("secrets: formato cifrado no válido")
)

// Cipher cifra y descifra cadenas con AES-256-GCM.
type Cipher struct {
	aead cipher.AEAD
}

// New construye un Cipher a partir de una clave de 32 bytes.
func New(key []byte) (*Cipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secrets: la clave debe tener 32 bytes, tiene %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secrets: aes: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secrets: gcm: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// NewFromBase64 construye un Cipher desde la clave en base64 estándar.
func NewFromBase64(encoded string) (*Cipher, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("secrets: clave en base64 no válida: %w", err)
	}
	return New(key)
}

// LoadOrCreate devuelve el Cipher del proceso. Prioridad: HELIOS_SECRETS_KEY,
// después el fichero dataDir/secrets.key. Si no existe ninguno, genera una
// clave nueva y la escribe con permisos 0600 para que la instalación arranque
// sin intervención.
func LoadOrCreate(dataDir string) (*Cipher, error) {
	if encoded := strings.TrimSpace(os.Getenv(EnvKey)); encoded != "" {
		return NewFromBase64(encoded)
	}
	path := filepath.Join(dataDir, keyFile)
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		return NewFromBase64(string(raw))
	case errors.Is(err, os.ErrNotExist):
		// Sigue abajo: se genera.
	default:
		return nil, fmt.Errorf("secrets: leer %s: %w", path, err)
	}

	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("secrets: generar clave: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("secrets: crear %s: %w", dataDir, err)
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(path, []byte(encoded), 0o600); err != nil {
		return nil, fmt.Errorf("secrets: escribir %s: %w", path, err)
	}
	return New(key)
}

// Seal cifra plain y devuelve "v1:" + base64(nonce || ciphertext).
func (c *Cipher) Seal(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("secrets: nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plain), []byte(prefix))
	return prefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open descifra un texto producido por Seal. Una cadena vacía se devuelve tal
// cual: representa "sin token".
func (c *Cipher) Open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if !strings.HasPrefix(sealed, prefix) {
		return "", ErrBadFormat
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, prefix))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrBadFormat, err)
	}
	if len(raw) < c.aead.NonceSize() {
		return "", ErrBadFormat
	}
	nonce, body := raw[:c.aead.NonceSize()], raw[c.aead.NonceSize():]
	plain, err := c.aead.Open(nil, nonce, body, []byte(prefix))
	if err != nil {
		return "", fmt.Errorf("secrets: descifrar: %w", err)
	}
	return string(plain), nil
}
