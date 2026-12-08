package mail

import (
	"bytes"
	"encoding/hex"
	"errors"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

// LoadMailSearchKey reads the key of recipient digests: 32 random bytes
// encoded as 64 hexadecimal characters, like the account recovery key. The
// file may end with a single LF or CRLF. Use a different key from the
// recovery key, and the same one on every process that queues mail.
func LoadMailSearchKey(path string) (*storage.MailSearchKey, error) {
	data, err := readRouteFile(path, 66)
	if err != nil {
		return nil, errors.New("read mail search key file")
	}
	defer clear(data)
	value := bytes.TrimSuffix(data, []byte("\n"))
	if len(value) != len(data) {
		value = bytes.TrimSuffix(value, []byte("\r"))
	}
	var raw [32]byte
	defer clear(raw[:])
	if len(value) != hex.EncodedLen(len(raw)) {
		return nil, errors.New("mail search key file must contain 64 hexadecimal characters")
	}
	if _, err = hex.Decode(raw[:], value); err != nil {
		return nil, errors.New("mail search key file must contain 64 hexadecimal characters")
	}
	return storage.NewMailSearchKey(raw), nil
}
