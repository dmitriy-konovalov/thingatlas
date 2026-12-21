package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent"
	"github.com/sysadminsmedia/homebox/backend/internal/data/ent/attachment"
	"github.com/sysadminsmedia/homebox/backend/internal/data/repo"
	"gocloud.dev/blob"
	"gocloud.dev/gcerrors"
)

var (
	// ErrOfflineBackupKitInvalidSelection rejects the whole ZIP request when
	// any selected attachment is malformed, foreign, removed, external or
	// derived.
	ErrOfflineBackupKitInvalidSelection = errors.New("invalid backup kit selection")
	// ErrOfflineBackupKitFileUnavailable marks a listed original whose stored
	// blob can no longer be opened.
	ErrOfflineBackupKitFileUnavailable = errors.New("backup kit file is unavailable")
)

// OfflineBackupKitFile is one validated original attachment selected for the
// streaming ZIP backup kit.
type OfflineBackupKitFile struct {
	AttachmentID uuid.UUID
	EntityID     uuid.UUID
	Title        string
	SafeTitle    string
	MimeType     string
	Path         string
}

type offlineBackupKitManifest struct {
	ContractVersion int                            `json:"contractVersion"`
	CollectionID    uuid.UUID                      `json:"collectionId"`
	CapturedAt      string                         `json:"capturedAt"`
	CSVFile         string                         `json:"csvFile"`
	Files           []offlineBackupKitManifestFile `json:"files"`
}

type offlineBackupKitManifestFile struct {
	AttachmentID uuid.UUID `json:"attachmentId"`
	EntityID     uuid.UUID `json:"entityId"`
	Title        string    `json:"title"`
	MimeType     string    `json:"mimeType"`
	SizeBytes    int64     `json:"sizeBytes"`
	Path         string    `json:"path"`
}

// OfflineBackupKitCSV encodes the collection's existing readable entity CSV
// format at request time.
func (svc *EntityService) OfflineBackupKitCSV(ctx context.Context, gid uuid.UUID, hbURL string) ([]byte, error) {
	rows, err := svc.ExportCSV(ctx, gid, hbURL)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	if err := writer.WriteAll(rows); err != nil {
		return nil, err
	}
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ResolveOfflineBackupKitFiles validates the entire explicit selection before
// any response body is produced. It checks ownership against the path
// collection and that every selected blob is readable.
func (svc *EntityService) ResolveOfflineBackupKitFiles(ctx context.Context, gid uuid.UUID, ids []uuid.UUID) ([]OfflineBackupKitFile, error) {
	collectionPrefix := gid.String() + "/documents/"
	files := make([]OfflineBackupKitFile, 0, len(ids))
	for _, id := range ids {
		att, err := svc.repo.Attachments.Get(ctx, gid, id)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, ErrOfflineBackupKitInvalidSelection
			}
			return nil, err
		}
		if att.Type == attachment.TypeThumbnail || att.MimeType == repo.MimeTypeLinkURL {
			return nil, ErrOfflineBackupKitInvalidSelection
		}
		if att.Edges.Entity == nil || att.Path == "" || !strings.HasPrefix(att.Path, collectionPrefix) {
			return nil, ErrOfflineBackupKitInvalidSelection
		}
		files = append(files, OfflineBackupKitFile{
			AttachmentID: att.ID,
			EntityID:     att.Edges.Entity.ID,
			Title:        att.Title,
			SafeTitle:    offlineBackupKitSafeTitle(att.Title),
			MimeType:     att.MimeType,
			Path:         att.Path,
		})
	}

	bucket, err := blob.OpenBucket(ctx, svc.repo.Attachments.GetConnString())
	if err != nil {
		return nil, err
	}
	defer func() { _ = bucket.Close() }()

	for _, file := range files {
		reader, err := bucket.NewReader(ctx, svc.repo.Attachments.GetFullPath(file.Path), nil)
		if err != nil {
			if gcerrors.Code(err) == gcerrors.NotFound {
				return nil, ErrOfflineBackupKitFileUnavailable
			}
			return nil, err
		}
		if err := reader.Close(); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// WriteOfflineBackupKitZip streams inventory.csv, the selected original files
// and manifest.json directly to out. It creates no server-side archive.
func (svc *EntityService) WriteOfflineBackupKitZip(
	ctx context.Context,
	out io.Writer,
	gid uuid.UUID,
	capturedAt time.Time,
	csvBody []byte,
	files []OfflineBackupKitFile,
) error {
	bucket, err := blob.OpenBucket(ctx, svc.repo.Attachments.GetConnString())
	if err != nil {
		return err
	}
	defer func() { _ = bucket.Close() }()

	zw := zip.NewWriter(out)
	createEntry := func(name string) (io.Writer, error) {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.Modified = capturedAt
		return zw.CreateHeader(header)
	}

	csvEntry, err := createEntry("inventory.csv")
	if err != nil {
		return err
	}
	if _, err := csvEntry.Write(csvBody); err != nil {
		return err
	}

	manifestFiles := make([]offlineBackupKitManifestFile, 0, len(files))
	for _, file := range files {
		entryPath := "attachments/" + file.AttachmentID.String() + "/" + file.SafeTitle
		entry, err := createEntry(entryPath)
		if err != nil {
			return err
		}
		reader, err := bucket.NewReader(ctx, svc.repo.Attachments.GetFullPath(file.Path), nil)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(entry, reader)
		closeErr := reader.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		manifestFiles = append(manifestFiles, offlineBackupKitManifestFile{
			AttachmentID: file.AttachmentID,
			EntityID:     file.EntityID,
			Title:        file.Title,
			MimeType:     file.MimeType,
			SizeBytes:    written,
			Path:         entryPath,
		})
	}

	manifestBody, err := json.Marshal(offlineBackupKitManifest{
		ContractVersion: 1,
		CollectionID:    gid,
		CapturedAt:      capturedAt.UTC().Format(time.RFC3339),
		CSVFile:         "inventory.csv",
		Files:           manifestFiles,
	})
	if err != nil {
		return err
	}
	manifestEntry, err := createEntry("manifest.json")
	if err != nil {
		return err
	}
	if _, err := manifestEntry.Write(manifestBody); err != nil {
		return err
	}
	return zw.Close()
}

// offlineBackupKitSafeTitle turns an attachment title into one safe UTF-8 path
// component. It keeps readable Unicode names, removes separators and control
// characters, and eliminates ".." so a title can never traverse the ZIP tree.
func offlineBackupKitSafeTitle(title string) string {
	title = strings.ToValidUTF8(title, "_")
	title = strings.ReplaceAll(title, "\\", "/")
	if index := strings.LastIndex(title, "/"); index >= 0 {
		title = title[index+1:]
	}
	var b strings.Builder
	for _, r := range title {
		switch {
		case r == 0 || unicode.IsControl(r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	name := b.String()
	for strings.Contains(name, "..") {
		name = strings.ReplaceAll(name, "..", ".")
	}
	name = strings.Trim(name, " .")
	if len(name) > 180 {
		runes := []rune(name)
		for len(string(runes)) > 180 {
			runes = runes[:len(runes)-1]
		}
		name = strings.Trim(string(runes), " .")
	}
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	return name
}
