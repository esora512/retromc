package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packethandler"
	"github.com/leNicDev/retromc/player"
)

const (
	b2FileName           = "world.tar.gz"
	b2DefaultKeepBackups = 10
)

// b2Client talks to Backblaze B2's native (non-S3) API. Credentials come
// from the KEY_ID, APP_KEY and B2_BUCKET env vars.
type b2Client struct {
	keyID  string
	appKey string
	bucket string
	keep   int
	http   *http.Client
}

func newB2Client() *b2Client {
	keyID := os.Getenv("KEY_ID")
	appKey := os.Getenv("APP_KEY")
	bucket := os.Getenv("B2_BUCKET")
	if keyID == "" || appKey == "" || bucket == "" {
		return nil
	}
	keep, err := strconv.Atoi(os.Getenv("B2_KEEP_BACKUPS"))
	if err != nil || keep < 1 {
		keep = b2DefaultKeepBackups
	}
	return &b2Client{keyID: keyID, appKey: appKey, bucket: bucket, keep: keep, http: &http.Client{Timeout: 60 * time.Second}}
}

type b2Session struct {
	apiURL      string
	downloadURL string
	authToken   string
	accountID   string
	bucketID    string
}

func (c *b2Client) authorize() (*b2Session, error) {
	req, err := http.NewRequest(http.MethodGet, "https://api.backblazeb2.com/b2api/v2/b2_authorize_account", nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.keyID, c.appKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("b2_authorize_account: %s: %s", resp.Status, body)
	}

	var out struct {
		AccountID          string `json:"accountId"`
		AuthorizationToken string `json:"authorizationToken"`
		APIURL             string `json:"apiUrl"`
		DownloadURL        string `json:"downloadUrl"`
		Allowed            struct {
			BucketID string `json:"bucketId"`
		} `json:"allowed"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}

	sess := &b2Session{
		apiURL:      out.APIURL,
		downloadURL: out.DownloadURL,
		authToken:   out.AuthorizationToken,
		accountID:   out.AccountID,
		bucketID:    out.Allowed.BucketID,
	}
	if sess.bucketID == "" {
		bucketID, err := c.resolveBucketID(sess)
		if err != nil {
			return nil, err
		}
		sess.bucketID = bucketID
	}
	return sess, nil
}

// resolveBucketID looks up the bucket ID by name. Only needed if the
// application key isn't already restricted to a single bucket.
func (c *b2Client) resolveBucketID(sess *b2Session) (string, error) {
	reqBody, _ := json.Marshal(map[string]string{
		"accountId":  sess.accountID,
		"bucketName": c.bucket,
	})
	req, err := http.NewRequest(http.MethodPost, sess.apiURL+"/b2api/v2/b2_list_buckets", bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", sess.authToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("b2_list_buckets: %s: %s", resp.Status, body)
	}

	var out struct {
		Buckets []struct {
			BucketID   string `json:"bucketId"`
			BucketName string `json:"bucketName"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", err
	}
	for _, b := range out.Buckets {
		if b.BucketName == c.bucket {
			return b.BucketID, nil
		}
	}
	return "", fmt.Errorf("bucket %q not found", c.bucket)
}

var errB2NotFound = errors.New("b2: file not found")

// download streams the file into a temp file, so a large world never has to fit in memory.
// The caller must close and remove the returned file.
func (c *b2Client) download(fileName string) (*os.File, error) {
	sess, err := c.authorize()
	if err != nil {
		return nil, err
	}

	u := sess.downloadURL + "/file/" + c.bucket + "/" + url.PathEscape(fileName)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", sess.authToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errB2NotFound
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("b2 download: %s: %s", resp.Status, body)
	}

	f, err := os.CreateTemp("", "retromc-restore-*.tar.gz")
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return f, nil
}

func (c *b2Client) upload(fileName string, data io.Reader, size int64, sha1Hex string) error {
	sess, err := c.authorize()
	if err != nil {
		return err
	}

	reqBody, _ := json.Marshal(map[string]string{"bucketId": sess.bucketID})
	req, err := http.NewRequest(http.MethodPost, sess.apiURL+"/b2api/v2/b2_get_upload_url", bytes.NewReader(reqBody))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", sess.authToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("b2_get_upload_url: %s: %s", resp.Status, body)
	}

	var uploadInfo struct {
		UploadURL          string `json:"uploadUrl"`
		AuthorizationToken string `json:"authorizationToken"`
	}
	if err := json.Unmarshal(body, &uploadInfo); err != nil {
		return err
	}

	uploadReq, err := http.NewRequest(http.MethodPost, uploadInfo.UploadURL, data)
	if err != nil {
		return err
	}
	uploadReq.Header.Set("Authorization", uploadInfo.AuthorizationToken)
	uploadReq.Header.Set("X-Bz-File-Name", url.PathEscape(fileName))
	uploadReq.Header.Set("Content-Type", "b2/x-auto")
	uploadReq.Header.Set("X-Bz-Content-Sha1", sha1Hex)
	uploadReq.ContentLength = size

	uploadResp, err := c.http.Do(uploadReq)
	if err != nil {
		return err
	}
	defer uploadResp.Body.Close()
	if uploadResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(uploadResp.Body)
		return fmt.Errorf("b2 upload: %s: %s", uploadResp.Status, respBody)
	}
	return nil
}

func (c *b2Client) call(sess *b2Session, endpoint string, reqBody any, out any) error {
	body, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, sess.apiURL+"/b2api/v2/"+endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", sess.authToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s: %s", endpoint, resp.Status, respBody)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(respBody, out)
}

func (c *b2Client) pruneVersions(fileName string) (int, error) {
	sess, err := c.authorize()
	if err != nil {
		return 0, err
	}

	var ids []string
	req := map[string]any{"bucketId": sess.bucketID, "startFileName": fileName, "prefix": fileName, "maxFileCount": 1000}
	for {
		var out struct {
			Files []struct {
				FileName string `json:"fileName"`
				FileID   string `json:"fileId"`
				Action   string `json:"action"`
			} `json:"files"`
			NextFileName *string `json:"nextFileName"`
			NextFileID   *string `json:"nextFileId"`
		}
		if err := c.call(sess, "b2_list_file_versions", req, &out); err != nil {
			return 0, err
		}
		for _, f := range out.Files {
			if f.FileName == fileName && f.Action == "upload" {
				ids = append(ids, f.FileID)
			}
		}
		if out.NextFileName == nil || out.NextFileID == nil || *out.NextFileName != fileName {
			break
		}
		req["startFileName"], req["startFileId"] = *out.NextFileName, *out.NextFileID
	}

	deleted := 0
	for _, id := range ids[min(c.keep, len(ids)):] {
		if err := c.call(sess, "b2_delete_file_version", map[string]string{"fileName": fileName, "fileId": id}, nil); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

// archiveDir tars+gzips dir's contents (relative paths, no leading dir
// component) into a temp file, positioned at its start, and returns its size and SHA-1.
// The caller must close and remove the file.
func archiveDir(dir string) (f *os.File, size int64, sha1Hex string, err error) {
	tmp, err := os.CreateTemp("", "retromc-backup-*.tar.gz")
	if err != nil {
		return nil, 0, "", err
	}
	f = tmp
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	hash := sha1.New()
	gw := gzip.NewWriter(io.MultiWriter(f, hash))
	tw := tar.NewWriter(gw)

	err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if os.IsNotExist(err) && path != dir {
			return nil
		}
		if err != nil {
			return err
		}
		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if relPath == "." {
			return nil
		}

		var f *os.File
		if !info.IsDir() {
			if f, err = os.Open(path); os.IsNotExist(err) {
				return nil
			} else if err != nil {
				return err
			}
			defer f.Close()
			if info, err = f.Stat(); err != nil {
				return err
			}
		}

		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(relPath)
		if err := tw.WriteHeader(hdr); err != nil || f == nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return nil, 0, "", err
	}
	if err = tw.Close(); err != nil {
		return nil, 0, "", err
	}
	if err = gw.Close(); err != nil {
		return nil, 0, "", err
	}
	if size, err = f.Seek(0, io.SeekCurrent); err != nil {
		return nil, 0, "", err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, "", err
	}
	return f, size, hex.EncodeToString(hash.Sum(nil)), nil
}

// extractArchive unpacks a tar.gz stream (as produced by archiveDir) into
// destDir, creating it if needed.
func extractArchive(data io.Reader, destDir string) error {
	gr, err := gzip.NewReader(data)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)

	cleanDest := filepath.Clean(destDir)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		target := filepath.Join(cleanDest, filepath.FromSlash(hdr.Name))
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry %q escapes destination", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			f.Close()
		}
	}
}

// restoreWorldFromB2 downloads and extracts the last backup into worldDir,
// if one exists. Meant to run once at startup, before the world starts
// accepting connections.
func restoreWorldFromB2(b2 *b2Client, worldDir string) {
	data, err := b2.download(b2FileName)
	if err == nil {
		defer os.Remove(data.Name())
		defer data.Close()
	}
	if err != nil {
		if errors.Is(err, errB2NotFound) {
			log.Println("B2: no existing backup found, starting with a fresh world")
			return
		}
		log.Println("B2: failed to download backup, starting with a fresh world:", err)
		return
	}
	tmpDir := worldDir + ".restore"
	oldDir := worldDir + ".old"
	os.RemoveAll(tmpDir)
	if err := extractArchive(data, tmpDir); err != nil {
		os.RemoveAll(tmpDir)
		log.Println("B2: failed to extract backup, keeping local world:", err)
		return
	}
	os.RemoveAll(oldDir)
	if err := os.Rename(worldDir, oldDir); err != nil && !os.IsNotExist(err) {
		os.RemoveAll(tmpDir)
		log.Println("B2: failed to move local world aside, keeping it:", err)
		return
	}
	if err := os.Rename(tmpDir, worldDir); err != nil {
		os.Rename(oldDir, worldDir)
		log.Println("B2: failed to swap in restored world, keeping local world:", err)
		return
	}
	log.Printf("B2: restored world from backup (previous local world kept in %s)", oldDir)
}

// setupB2 restores the world from B2 and enables /save uploads when
// KEY_ID, APP_KEY and B2_BUCKET are set, regardless of where the server runs.
func setupB2(world *level.World) *b2Client {
	b2 := newB2Client()
	if b2 == nil {
		log.Println("B2 credentials not set (KEY_ID/APP_KEY/B2_BUCKET); world backups disabled")
		return nil
	}
	restoreWorldFromB2(b2, world.WorldDir)
	world.SetTriggerManualBackup(func() {
		go backupWorldToB2(b2, world)
	})
	return b2
}

func startPersistence(world *level.World, b2 *b2Client) {
	if b2 != nil {
		startBackupLoop(b2, world)
	} else {
		startShutdownSave(world)
	}
}

// flushWorld saves all loaded chunks, their entities and online players on the game loop.
func flushWorld(world *level.World) error {
	done := make(chan error, 1)
	world.Enqueue(func() {
		if err := level.SaveMcRegionSync(world, world.WorldDir); err != nil {
			done <- err
			return
		}
		packethandler.Bots.SaveSync(world)
		done <- world.SaveAllPlayersSync()
	})
	return <-done
}

// startShutdownSave flushes the world to local disk on SIGTERM/SIGINT when B2 is not configured.
func startShutdownSave(world *level.World) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		announceDiscordShutdown()
		log.Println("Shutting down, saving world...")
		if err := flushWorld(world); err != nil {
			log.Println("Failed to save world on shutdown:", err)
			os.Exit(1)
		}
		log.Println("World saved")
		os.Exit(0)
	}()
}

// backupWorldToB2 flushes the world to disk and uploads a fresh archive.
func backupWorldToB2(b2 *b2Client, world *level.World) {
	if err := flushWorld(world); err != nil {
		log.Println("B2: failed to flush world before backup:", err)
		return
	}

	data, size, sha1Hex, err := archiveDir(world.WorldDir)
	if err != nil {
		log.Println("B2: failed to archive world:", err)
		return
	}
	defer os.Remove(data.Name())
	defer data.Close()
	if err := b2.upload(b2FileName, data, size, sha1Hex); err != nil {
		log.Println("B2: failed to upload backup:", err)
		return
	}
	log.Printf("B2: backup uploaded (%d bytes)", size)
	if deleted, err := b2.pruneVersions(b2FileName); err != nil {
		log.Println("B2: failed to delete old backups:", err)
	} else if deleted > 0 {
		log.Printf("B2: deleted %d old backup(s), keeping the newest %d", deleted, b2.keep)
	}
}

// startBackupLoop periodically backs up the world while players are online, and does one last backup
// on SIGTERM/SIGINT so a Render redeploy or restart doesn't lose anything.
func startBackupLoop(b2 *b2Client, world *level.World) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigCh
		announceDiscordShutdown()
		log.Println("Shutting down, backing up world to B2 first...")
		backupWorldToB2(b2, world)
		os.Exit(0)
	}()

	go func() {
		ticker := time.NewTicker(60 * time.Minute)
		defer ticker.Stop()
		dirty := false
		for range ticker.C {
			online := make(chan int, 1)
			world.Enqueue(func() {
				n := 0
				world.ForEachPlayer(func(*player.Player) { n++ })
				online <- n
			})
			if <-online > 0 {
				dirty = true
			} else if !dirty {
				continue
			} else {
				dirty = false
			}
			backupWorldToB2(b2, world)
		}
	}()
}
