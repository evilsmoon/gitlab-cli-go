// Package crypto implementa cifrado/descifrado AES-256-CBC compatible con CryptoJS.
// El formato es idéntico al de CryptoJS.AES.encrypt(msg, passphrase):
//   base64("Salted__" + salt[8] + ciphertext_CBC_PKCS7)
// con clave derivada por EVP_BytesToKey(MD5, 1 iter, key=32, iv=16).
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"strings"
)

const prefix = "enc:"

// Encrypt cifra plaintext con passphrase usando AES-256-CBC (formato CryptoJS).
// Devuelve "enc:<base64>".
func Encrypt(plaintext, passphrase string) (string, error) {
	if passphrase == "" || plaintext == "" {
		return plaintext, nil
	}
	salt := make([]byte, 8)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", err
	}
	key, iv := evpBytesToKey([]byte(passphrase), salt)

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	padded := pkcs7Pad([]byte(plaintext))
	dst := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(dst, padded)

	out := make([]byte, 0, 16+len(dst))
	out = append(out, []byte("Salted__")...)
	out = append(out, salt...)
	out = append(out, dst...)
	return prefix + base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt descifra un valor "enc:<base64>" producido por Encrypt o por CryptoJS.
// Si el valor no tiene el prefijo "enc:" lo devuelve sin cambios.
func Decrypt(value, passphrase string) (string, error) {
	if passphrase == "" || !strings.HasPrefix(value, prefix) {
		return value, nil
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil {
		return value, err
	}
	if len(data) < 16 || string(data[:8]) != "Salted__" {
		return value, errors.New("crypto: formato inválido")
	}
	salt := data[8:16]
	encrypted := data[16:]

	key, iv := evpBytesToKey([]byte(passphrase), salt)
	block, err := aes.NewCipher(key)
	if err != nil {
		return value, err
	}
	if len(encrypted)%aes.BlockSize != 0 {
		return value, errors.New("crypto: longitud de bloque inválida")
	}
	dst := make([]byte, len(encrypted))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(dst, encrypted)

	unpadded, err := pkcs7Unpad(dst)
	if err != nil {
		return value, err
	}
	return string(unpadded), nil
}

// MaybeEncrypt cifra solo si la passphrase está definida y el valor no está ya cifrado.
func MaybeEncrypt(value, passphrase string) string {
	if passphrase == "" || strings.HasPrefix(value, prefix) {
		return value
	}
	enc, err := Encrypt(value, passphrase)
	if err != nil {
		return value
	}
	return enc
}

// MaybeDecrypt descifra solo si la passphrase está definida.
func MaybeDecrypt(value, passphrase string) string {
	dec, _ := Decrypt(value, passphrase)
	return dec
}

// ── helpers ──────────────────────────────────────────────────────────────────

// evpBytesToKey replica EVP_BytesToKey de OpenSSL con MD5, 1 iteración,
// key=32 bytes, iv=16 bytes — el mismo algoritmo que usa CryptoJS por defecto.
func evpBytesToKey(password, salt []byte) (key, iv []byte) {
	derived := make([]byte, 0, 48)
	prev := []byte{}
	for len(derived) < 48 {
		h := md5.New()
		h.Write(prev)
		h.Write(password)
		h.Write(salt)
		prev = h.Sum(nil)
		derived = append(derived, prev...)
	}
	return derived[:32], derived[32:48]
}

func pkcs7Pad(data []byte) []byte {
	pad := aes.BlockSize - len(data)%aes.BlockSize
	out := make([]byte, len(data)+pad)
	copy(out, data)
	for i := len(data); i < len(out); i++ {
		out[i] = byte(pad)
	}
	return out
}

func pkcs7Unpad(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("crypto: datos vacíos")
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(data) {
		return nil, errors.New("crypto: padding inválido")
	}
	return data[:len(data)-pad], nil
}
