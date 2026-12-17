package history

import (
	"crypto/rand"
	"encoding/json/v2"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

type S3Credentials struct {
	ID, Secret, Token string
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

var inlineMedia = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".gif": "image/gif", ".avif": "image/avif",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".flac": "audio/flac",
}

func signS3(e UploadEndpoint, sealedValue string, file PreparedUpload) (UploadGrant, error) {
	var keys S3Credentials
	if !e.validS3() || file.Size > 5<<30 || json.Unmarshal([]byte(sealedValue), &keys) != nil || keys.ID == "" || keys.Secret == "" {
		return UploadGrant{}, ErrUploadRefused
	}
	u, _ := url.Parse(e.UploadBase)
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	if e.Addressing == "virtual" {
		u.Host = e.Bucket + "." + u.Host
	} else {
		u.Path += e.Bucket + "/"
	}
	key := rand.Text()
	kind := "attachment"
	ext := strings.ToLower(path.Ext(file.Name))
	if inlineMedia[ext] == strings.ToLower(file.MediaType) {
		kind = "inline"
		key += ext
	}
	disposition := mime.FormatMediaType(kind, map[string]string{"filename": uploads.CleanName(file.Name)})
	u.Path += key
	u.RawQuery = "X-Amz-Expires=300"
	req := &http.Request{Method: http.MethodPut, URL: u, ContentLength: file.Size, Header: http.Header{"Content-Type": {file.MediaType}, "Content-Disposition": {disposition}}}
	credentials := aws.Credentials{AccessKeyID: keys.ID, SecretAccessKey: keys.Secret, SessionToken: keys.Token}
	signed, _, err := v4.NewSigner().PresignHTTP(req.Context(), credentials, req, "UNSIGNED-PAYLOAD", "s3", e.Region, time.Now().UTC())
	if err != nil {
		return UploadGrant{}, ErrUploadRefused
	}
	return UploadGrant{Endpoint: e, PutURL: signed, Disposition: disposition}, nil
}
