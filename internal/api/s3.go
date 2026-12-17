package api

import (
	"context"
	"crypto/rand"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/uploads"
)

var inlineMedia = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".webp": "image/webp", ".gif": "image/gif", ".avif": "image/avif",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".flac": "audio/flac",
}

type signedPut struct {
	PutURL      string `json:"putUrl,omitempty"`
	Disposition string `json:"disposition,omitempty"`
	ExpiresIn   int64  `json:"expiresIn,omitzero"`
}

func signS3(ctx context.Context, e history.UploadEndpoint, keys history.S3Credentials, file history.PreparedUpload) (signedPut, error) {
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
	const validity = 5 * time.Minute
	now := time.Now().UTC().Truncate(time.Second)
	u.RawQuery = "X-Amz-Expires=" + strconv.Itoa(int(validity/time.Second))
	req := &http.Request{Method: http.MethodPut, URL: u, ContentLength: file.Size, Header: http.Header{"Content-Type": {file.MediaType}, "Content-Disposition": {disposition}}}
	credentials := aws.Credentials{AccessKeyID: keys.ID, SecretAccessKey: keys.Secret, SessionToken: keys.Token}
	signed, _, err := v4.NewSigner().PresignHTTP(ctx, credentials, req, "UNSIGNED-PAYLOAD", "s3", e.Region, now)
	if err != nil {
		return signedPut{}, history.ErrUploadRefused
	}
	return signedPut{PutURL: signed, Disposition: disposition, ExpiresIn: int64(validity / time.Second)}, nil
}
