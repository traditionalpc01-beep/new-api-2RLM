package store

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const payloadMagic = "RA01"

type Index struct {
	ID                string    `json:"id"`
	RequestID         string    `json:"request_id,omitempty"`
	ReplayOfID        string    `json:"replay_of_id,omitempty"`
	StartedAt         time.Time `json:"started_at"`
	FinishedAt        time.Time `json:"finished_at"`
	Method            string    `json:"method"`
	Path              string    `json:"path"`
	Model             string    `json:"model,omitempty"`
	Status            int       `json:"status"`
	Stream            bool      `json:"stream"`
	ContentType       string    `json:"content_type,omitempty"`
	DurationMS        int64     `json:"duration_ms"`
	RequestBytes      int64     `json:"request_bytes"`
	ResponseBytes     int64     `json:"response_bytes"`
	RequestTruncated  bool      `json:"request_truncated"`
	ResponseTruncated bool      `json:"response_truncated"`
	CaptureSkipped    bool      `json:"capture_skipped,omitempty"`
	ClientIP          string    `json:"client_ip,omitempty"`
}

type Payload struct {
	Trace struct {
		RequestURI      string              `json:"request_uri"`
		RequestHeaders  map[string][]string `json:"request_headers"`
		RequestBody     []byte              `json:"request_body"`
		ResponseHeaders map[string][]string `json:"response_headers"`
		ResponseBody    []byte              `json:"response_body"`
	} `json:"trace"`
}

type ReportEnvelope struct {
	RequestID  string          `json:"requestId"`
	Context    json.RawMessage `json:"context,omitempty"`
	Record     json.RawMessage `json:"record,omitempty"`
	ReceivedAt time.Time       `json:"receivedAt"`
}

type Store struct {
	mu        sync.RWMutex
	root      string
	payloads  string
	key       []byte
	aead      cipher.AEAD
	index     map[string]Index
	indexFile *os.File
	closed    bool
}

func New(root string, key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, errors.New("AES-256 key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "payloads"), 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "reports"), 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "plugin-events"), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(root, "index.jsonl"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	s := &Store{root: root, payloads: filepath.Join(root, "payloads"), key: append([]byte(nil), key...), aead: aead, index: map[string]Index{}, indexFile: f}
	if err := s.loadIndex(); err != nil {
		_ = f.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) loadIndex() error {
	if _, err := s.indexFile.Seek(0, io.SeekStart); err != nil {
		return err
	}
	scanner := bufio.NewScanner(s.indexFile)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var item Index
		if err := json.Unmarshal(scanner.Bytes(), &item); err != nil {
			// Ignore a malformed line so one interrupted write cannot hide later traces.
			continue
		}
		if item.ID == "" {
			continue
		}
		s.index[item.ID] = item
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	_, err := s.indexFile.Seek(0, io.SeekEnd)
	return err
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.indexFile != nil {
		return s.indexFile.Close()
	}
	return nil
}

func (s *Store) SaveTrace(index Index, payload Payload) error {
	if index.ID == "" {
		return errors.New("trace id is required")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	sealed, err := s.seal(compressed.Bytes())
	if err != nil {
		return err
	}
	payloadPath := filepath.Join(s.payloads, index.ID+".bin")
	if err := writeAtomic(payloadPath, sealed, 0600); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("store is closed")
	}
	line, err := json.Marshal(index)
	if err != nil {
		return err
	}
	if _, err := s.indexFile.Write(append(line, '\n')); err != nil {
		return err
	}
	if err := s.indexFile.Sync(); err != nil {
		return err
	}
	s.index[index.ID] = index
	return nil
}

func (s *Store) SaveReport(report ReportEnvelope) error {
	if strings.TrimSpace(report.RequestID) == "" {
		return errors.New("requestId is required")
	}
	if report.ReceivedAt.IsZero() {
		report.ReceivedAt = time.Now().UTC()
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	sealed, err := s.seal(compressed.Bytes())
	if err != nil {
		return err
	}
	name := reportFilename(report.RequestID)
	return writeAtomic(filepath.Join(s.root, "reports", name+".bin"), sealed, 0600)
}

func (s *Store) GetReport(requestID string) (*ReportEnvelope, error) {
	if requestID == "" {
		return nil, nil
	}
	path := filepath.Join(s.root, "reports", reportFilename(requestID)+".bin")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.open(data)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var report ReportEnvelope
	if err := json.NewDecoder(zr).Decode(&report); err != nil {
		return nil, err
	}
	return &report, nil
}

func (s *Store) GetPayload(id string) (*Payload, error) {
	if !validID(id) {
		return nil, os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(s.payloads, id+".bin"))
	if err != nil {
		return nil, err
	}
	plain, err := s.open(data)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var payload Payload
	if err := json.NewDecoder(zr).Decode(&payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

func (s *Store) GetIndex(id string) (Index, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.index[id]
	return item, ok
}

func (s *Store) List(limit int, search string, status int) []Index {
	s.mu.RLock()
	items := make([]Index, 0, len(s.index))
	for _, item := range s.index {
		if status > 0 && item.Status != status {
			continue
		}
		if search != "" {
			needle := strings.ToLower(search)
			if !strings.Contains(strings.ToLower(item.Model+" "+item.Path+" "+item.ID+" "+item.RequestID), needle) {
				continue
			}
		}
		items = append(items, item)
	}
	s.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].StartedAt.After(items[j].StartedAt) })
	if limit < 1 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}

func (s *Store) seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(payloadMagic)+len(nonce)+len(plain)+s.aead.Overhead())
	out = append(out, payloadMagic...)
	out = append(out, nonce...)
	out = s.aead.Seal(out, nonce, plain, []byte(payloadMagic))
	return out, nil
}

func (s *Store) open(data []byte) ([]byte, error) {
	if len(data) < len(payloadMagic)+s.aead.NonceSize()+s.aead.Overhead() || string(data[:len(payloadMagic)]) != payloadMagic {
		return nil, errors.New("invalid encrypted payload format")
	}
	nonce := data[len(payloadMagic) : len(payloadMagic)+s.aead.NonceSize()]
	ciphertext := data[len(payloadMagic)+s.aead.NonceSize():]
	return s.aead.Open(nil, nonce, ciphertext, []byte(payloadMagic))
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func reportFilename(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:])
}

func validID(id string) bool {
	if len(id) < 16 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func BodyText(data []byte) (string, bool) {
	if !utf8.Valid(data) {
		return base64.StdEncoding.EncodeToString(data), false
	}
	return string(data), true
}
