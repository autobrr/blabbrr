package history

import (
	"encoding/json/v2"
	"net"
	"net/url"
	"regexp"
	"strings"
)

type S3Credentials struct {
	ID     string `json:"ID"`
	Secret string `json:"Secret"`
	Token  string `json:"Token"`
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
var signingRegion = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func (e UploadEndpoint) validS3() bool {
	u, err := url.Parse(e.UploadBase)
	if err != nil || u.Path != "/" || !validUploadBase(e.UploadBase) || !bucketName.MatchString(e.Bucket) || strings.Contains(e.Bucket, "..") || net.ParseIP(e.Bucket) != nil || !signingRegion.MatchString(e.Region) {
		return false
	}
	return e.Addressing == "path" || (e.Addressing == "virtual" && net.ParseIP(u.Hostname()) == nil && !strings.Contains(e.Bucket, "."))
}

func decodeS3(plaintext string) (*S3Credentials, error) {
	var keys S3Credentials
	if json.Unmarshal([]byte(plaintext), &keys) != nil || keys.ID == "" || keys.Secret == "" {
		return nil, ErrUploadRefused
	}
	return &keys, nil
}

func authorizeS3(e UploadEndpoint, plaintext string, file PreparedUpload) (UploadGrant, error) {
	if !e.validS3() || file.Size > 5<<30 {
		return UploadGrant{}, ErrUploadRefused
	}
	keys, err := decodeS3(plaintext)
	if err != nil {
		return UploadGrant{}, err
	}
	return UploadGrant{Endpoint: e, S3: keys}, nil
}
