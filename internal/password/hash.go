package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	saltLength  = 16
	parallelism = 2
	keyLength   = 32
)

func Hash(plain string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("read salt: %w", err)
	}

	const memory, iterations = 64 * 1024, 4
	hash := argon2.IDKey([]byte(plain), salt, iterations, memory, parallelism, keyLength)

	return fmt.Sprintf(
		"$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		memory,
		iterations,
		parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

func Verify(encoded, plain string) (bool, error) {
	params, salt, expected, err := parse(encoded)
	if err != nil {
		return false, err
	}

	actual := argon2.IDKey([]byte(plain), salt, params.iterations, params.memory, params.parallelism, uint32(len(expected))) // #nosec G115 -- len() is always non-negative; int→uint32 is safe
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

type argonParams struct {
	memory      uint32
	iterations  uint32
	parallelism uint8
}

func parse(encoded string) (params argonParams, salt, hash []byte, err error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return argonParams{}, nil, nil, errors.New("invalid argon2id hash")
	}

	params = argonParams{}
	for _, item := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(item, "=", 2)
		if len(kv) != 2 {
			return argonParams{}, nil, nil, errors.New("invalid argon2id params")
		}
		value, parseErr := strconv.ParseUint(kv[1], 10, 32)
		if parseErr != nil {
			return argonParams{}, nil, nil, fmt.Errorf("parse argon2id param %s: %w", kv[0], parseErr)
		}
		switch kv[0] {
		case "m":
			params.memory = uint32(value)
		case "t":
			params.iterations = uint32(value)
		case "p":
			if value == 0 || value > 16 {
				return argonParams{}, nil, nil, errors.New("invalid argon2id parallelism")
			}
			params.parallelism = uint8(value)
		default:
			return argonParams{}, nil, nil, fmt.Errorf("unknown argon2id param %q", kv[0])
		}
	}

	if params.memory < 8*uint32(params.parallelism) || params.memory > 256*1024 || params.iterations == 0 || params.iterations > 16 || params.parallelism == 0 {
		return argonParams{}, nil, nil, errors.New("invalid argon2id params")
	}

	salt, err = base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return argonParams{}, nil, nil, fmt.Errorf("decode salt: %w", err)
	}
	hash, err = base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return argonParams{}, nil, nil, fmt.Errorf("decode hash: %w", err)
	}
	if len(salt) != saltLength || len(hash) != keyLength {
		return argonParams{}, nil, nil, errors.New("invalid argon2id salt or digest length")
	}
	return params, salt, hash, nil
}
