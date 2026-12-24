package settings

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/datastore"
	"github.com/portainer/portainer/api/filesystem"
	"github.com/portainer/portainer/api/internal/testhelpers"

	"github.com/segmentio/encoding/json"
	"github.com/stretchr/testify/require"
)

func TestSettingsResponsesHideS3BackupSecrets(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		method  string
		body    string
		logoURL string
	}{
		{name: "inspect", method: http.MethodGet},
		{name: "update", method: http.MethodPut, body: `{"LogoURL":"https://example.com/logo.png"}`, logoURL: "https://example.com/logo.png"},
		{
			name:    "update with blank S3 backup secrets",
			method:  http.MethodPut,
			body:    `{"LogoURL":"https://example.com/logo.png","S3BackupSettings":{"secretAccessKey":"","password":""}}`,
			logoURL: "https://example.com/logo.png",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, dataStore := datastore.MustNewTestStore(t, true, false)

			s3Settings := portainer.S3BackupSettings{
				AccessKeyID:     "access-key-id",
				SecretAccessKey: "stored-secret-access-key",
				BucketName:      "backup-bucket",
				Password:        "stored-backup-password",
			}

			settings, err := dataStore.Settings().Settings()
			require.NoError(t, err)
			settings.S3BackupSettings = s3Settings
			require.NoError(t, dataStore.Settings().UpdateSettings(settings))

			fileService, err := filesystem.NewService(t.TempDir(), "")
			require.NoError(t, err)

			handler := NewHandler(testhelpers.NewTestRequestBouncer())
			handler.DataStore = dataStore
			handler.FileService = fileService

			req := httptest.NewRequest(tt.method, "/settings", strings.NewReader(tt.body))
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())

			require.NotContains(t, rr.Body.String(), s3Settings.SecretAccessKey)
			require.NotContains(t, rr.Body.String(), s3Settings.Password)

			var returned portainer.Settings
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &returned))
			require.Equal(t, s3Settings.BucketName, returned.S3BackupSettings.BucketName)

			stored, err := dataStore.Settings().Settings()
			require.NoError(t, err)
			require.Equal(t, s3Settings, stored.S3BackupSettings)
			require.Equal(t, tt.logoURL, stored.LogoURL)
		})
	}
}
