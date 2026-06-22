package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const listenAddr = "127.0.0.1:18176"

const (
	MoreInfoSubWaitingReply = "waiting_reply"
	MoreInfoSubReplied      = "replied"
)

var (
	validEventTypes = map[string]bool{
		"temperature":    true,
		"delay":          true,
		"package_damage": true,
		"shortage":       true,
	}
	validStatuses = map[string]bool{
		"pending":   true,
		"approved":  true,
		"rejected":  true,
		"more_info": true,
	}
	validMoreInfoSubStatuses = map[string]bool{
		MoreInfoSubWaitingReply: true,
		MoreInfoSubReplied:      true,
	}
)

type SupplementMessage struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"createdAt"`
}

type Claim struct {
	ID                    string              `json:"id"`
	ShipmentNo            string              `json:"shipmentNo"`
	StoreName             string              `json:"storeName"`
	ContactName           string              `json:"contactName"`
	EventType             string              `json:"eventType"`
	TemperatureCelsius    float64             `json:"temperatureCelsius"`
	RequestedAmount       float64             `json:"requestedAmount"`
	Description           string              `json:"description"`
	Status                string              `json:"status"`
	ApprovedAmount        float64             `json:"approvedAmount"`
	HandlerNote           string              `json:"handlerNote"`
	CreatedAt             string              `json:"createdAt"`
	UpdatedAt             string              `json:"updatedAt"`
	MoreInfoSubStatus     string              `json:"moreInfoSubStatus,omitempty"`
	MoreInfoDeadline      string              `json:"moreInfoDeadline,omitempty"`
	SupplementMessages    []SupplementMessage `json:"supplementMessages,omitempty"`
	Version               int                 `json:"version"`
}

type ClaimListItem struct {
	ID                  string  `json:"id"`
	ShipmentNo          string  `json:"shipmentNo"`
	StoreName           string  `json:"storeName"`
	ContactName         string  `json:"contactName"`
	EventType           string  `json:"eventType"`
	TemperatureCelsius  float64 `json:"temperatureCelsius"`
	RequestedAmount     float64 `json:"requestedAmount"`
	Description         string  `json:"description"`
	Status              string  `json:"status"`
	ApprovedAmount      float64 `json:"approvedAmount"`
	HandlerNote         string  `json:"handlerNote"`
	CreatedAt           string  `json:"createdAt"`
	UpdatedAt           string  `json:"updatedAt"`
	MoreInfoSubStatus   string  `json:"moreInfoSubStatus,omitempty"`
	MoreInfoDeadline    string  `json:"moreInfoDeadline,omitempty"`
	LatestSupplementMsg string  `json:"latestSupplementMsg,omitempty"`
	IsOverdue           bool    `json:"isOverdue,omitempty"`
	RepliedCount        int     `json:"repliedCount,omitempty"`
	TotalMessages       int     `json:"totalMessages,omitempty"`
	Version             int     `json:"version"`
}

type createClaimRequest struct {
	ShipmentNo         string  `json:"shipmentNo"`
	StoreName          string  `json:"storeName"`
	ContactName        string  `json:"contactName"`
	EventType          string  `json:"eventType"`
	TemperatureCelsius float64 `json:"temperatureCelsius"`
	RequestedAmount    float64 `json:"requestedAmount"`
	Description        string  `json:"description"`
}

type resolveClaimRequest struct {
	Status         string  `json:"status"`
	ApprovedAmount float64 `json:"approvedAmount"`
	HandlerNote    string  `json:"handlerNote"`
	Version        int     `json:"version"`
}

type supplementRequest struct {
	Question string `json:"question"`
	Version  int    `json:"version"`
	Days     int    `json:"days"`
}

type supplementReply struct {
	Reply   string `json:"reply"`
	Version int    `json:"version"`
}

type forceRejectRequest struct {
	Reason  string `json:"reason"`
	Version int    `json:"version"`
}

type claimStore struct {
	mu     sync.RWMutex
	path   string
	claims []Claim
}

func main() {
	exePath, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	baseDir := filepath.Dir(exePath)
	store, err := newClaimStore(filepath.Join(baseDir, "data", "claims.json"))
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/claims", store.claimsHandler)
	mux.HandleFunc("/api/claims/", store.claimRouter)

	frontendDir := filepath.Clean(filepath.Join(baseDir, "..", "frontend"))
	mux.Handle("/", http.FileServer(http.Dir(frontendDir)))

	log.Printf("coldchain claim service listening on http://%s", listenAddr)
	log.Fatal(http.ListenAndServe(listenAddr, loggingMiddleware(mux)))
}

func newClaimStore(path string) (*claimStore, error) {
	store := &claimStore{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		store.claims = seedClaims()
		if err := store.saveLocked(); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(content))) == 0 {
		store.claims = seedClaims()
		if err := store.saveLocked(); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err := json.Unmarshal(content, &store.claims); err != nil {
		return nil, fmt.Errorf("read claims data: %w", err)
	}
	for i := range store.claims {
		if store.claims[i].SupplementMessages == nil {
			store.claims[i].SupplementMessages = []SupplementMessage{}
		}
	}
	return store, nil
}

func (s *claimStore) claimsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.listClaims(w, r)
	case http.MethodPost:
		s.createClaim(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *claimStore) claimRouter(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/claims/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "claim not found")
		return
	}
	id := parts[0]

	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			s.getClaim(w, r, id)
		case http.MethodPatch:
			s.resolveClaim(w, r, id)
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}

	if len(parts) >= 2 {
		action := parts[1]
		switch r.Method {
		case http.MethodPatch:
			switch action {
			case "supplement-request":
				s.requestSupplement(w, r, id)
			case "supplement-reply":
				s.replySupplement(w, r, id)
			case "force-reject":
				s.forceReject(w, r, id)
			default:
				writeError(w, http.StatusNotFound, "unknown action")
			}
		default:
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
		return
	}

	writeError(w, http.StatusNotFound, "claim not found")
}

func (s *claimStore) listClaims(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	eventType := strings.TrimSpace(r.URL.Query().Get("eventType"))
	if status != "" && !validStatuses[status] {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	if eventType != "" && !validEventTypes[eventType] {
		writeError(w, http.StatusBadRequest, "invalid event type")
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	var result []ClaimListItem
	for _, claim := range s.claims {
		if status != "" && claim.Status != status {
			continue
		}
		if eventType != "" && claim.EventType != eventType {
			continue
		}
		item := toListItem(claim, now)
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt > result[j].CreatedAt
	})
	writeJSON(w, http.StatusOK, result)
}

func toListItem(claim Claim, now time.Time) ClaimListItem {
	item := ClaimListItem{
		ID:                claim.ID,
		ShipmentNo:        claim.ShipmentNo,
		StoreName:         claim.StoreName,
		ContactName:       claim.ContactName,
		EventType:         claim.EventType,
		TemperatureCelsius: claim.TemperatureCelsius,
		RequestedAmount:   claim.RequestedAmount,
		Description:       claim.Description,
		Status:            claim.Status,
		ApprovedAmount:    claim.ApprovedAmount,
		HandlerNote:       claim.HandlerNote,
		CreatedAt:         claim.CreatedAt,
		UpdatedAt:         claim.UpdatedAt,
		MoreInfoSubStatus: claim.MoreInfoSubStatus,
		MoreInfoDeadline:  claim.MoreInfoDeadline,
		TotalMessages:     len(claim.SupplementMessages),
		Version:           claim.Version,
	}
	repliedCount := 0
	for _, m := range claim.SupplementMessages {
		if m.Role == "applicant" {
			repliedCount++
		}
	}
	item.RepliedCount = repliedCount
	if len(claim.SupplementMessages) > 0 {
		latest := claim.SupplementMessages[len(claim.SupplementMessages)-1]
		item.LatestSupplementMsg = latest.Content
	}
	if claim.MoreInfoDeadline != "" && claim.MoreInfoSubStatus != "" {
		if deadline, err := time.Parse(time.RFC3339, claim.MoreInfoDeadline); err == nil {
			item.IsOverdue = now.After(deadline)
		}
	}
	return item
}

func (s *claimStore) getClaim(w http.ResponseWriter, r *http.Request, id string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, claim := range s.claims {
		if claim.ID == id {
			enriched := enrichClaimStatus(claim, time.Now())
			writeJSON(w, http.StatusOK, enriched)
			return
		}
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func enrichClaimStatus(claim Claim, now time.Time) Claim {
	if claim.SupplementMessages == nil {
		claim.SupplementMessages = []SupplementMessage{}
	}
	return claim
}

func (s *claimStore) createClaim(w http.ResponseWriter, r *http.Request) {
	var req createClaimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.ShipmentNo = strings.TrimSpace(req.ShipmentNo)
	req.StoreName = strings.TrimSpace(req.StoreName)
	req.ContactName = strings.TrimSpace(req.ContactName)
	req.EventType = normalizeKey(req.EventType)
	req.Description = strings.TrimSpace(req.Description)
	if err := validateCreateRequest(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, claim := range s.claims {
		if strings.EqualFold(claim.ShipmentNo, req.ShipmentNo) {
			writeError(w, http.StatusConflict, "shipment claim already exists")
			return
		}
	}
	now := time.Now().Format(time.RFC3339)
	claim := Claim{
		ID:                 nextClaimID(now, len(s.claims)+1),
		ShipmentNo:         req.ShipmentNo,
		StoreName:          req.StoreName,
		ContactName:        req.ContactName,
		EventType:          req.EventType,
		TemperatureCelsius: req.TemperatureCelsius,
		RequestedAmount:    req.RequestedAmount,
		Description:        req.Description,
		Status:             "pending",
		ApprovedAmount:     0,
		HandlerNote:        "",
		CreatedAt:          now,
		UpdatedAt:          now,
		SupplementMessages: []SupplementMessage{},
		Version:            1,
	}
	s.claims = append(s.claims, claim)
	if err := s.saveLocked(); err != nil {
		writeError(w, http.StatusInternalServerError, "save claim failed")
		return
	}
	writeJSON(w, http.StatusCreated, claim)
}

func (s *claimStore) resolveClaim(w http.ResponseWriter, r *http.Request, id string) {
	var req resolveClaimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.Status = normalizeKey(req.Status)
	req.HandlerNote = strings.TrimSpace(req.HandlerNote)
	if err := validateResolveRequest(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		if req.Version > 0 && req.Version != s.claims[i].Version {
			writeError(w, http.StatusConflict, "数据已被其他操作修改，请刷新后重试")
			return
		}
		prevStatus := s.claims[i].Status
		s.claims[i].Status = req.Status
		s.claims[i].ApprovedAmount = req.ApprovedAmount
		s.claims[i].HandlerNote = req.HandlerNote
		s.claims[i].UpdatedAt = time.Now().Format(time.RFC3339)
		if req.Status != "more_info" {
			s.claims[i].MoreInfoSubStatus = ""
			s.claims[i].MoreInfoDeadline = ""
		} else {
			if s.claims[i].MoreInfoSubStatus == "" {
				s.claims[i].MoreInfoSubStatus = MoreInfoSubWaitingReply
			}
			if s.claims[i].MoreInfoDeadline == "" {
				deadline := time.Now().Add(3 * 24 * time.Hour)
				s.claims[i].MoreInfoDeadline = deadline.Format(time.RFC3339)
			}
			if prevStatus != "more_info" && req.HandlerNote != "" {
				msg := SupplementMessage{
					ID:        genMessageID(s.claims[i].UpdatedAt, len(s.claims[i].SupplementMessages)+1, "handler"),
					Role:      "handler",
					Content:   req.HandlerNote,
					CreatedAt: s.claims[i].UpdatedAt,
				}
				s.claims[i].SupplementMessages = append(s.claims[i].SupplementMessages, msg)
			}
		}
		s.claims[i].Version++
		if err := s.saveLocked(); err != nil {
			writeError(w, http.StatusInternalServerError, "save claim failed")
			return
		}
		writeJSON(w, http.StatusOK, enrichClaimStatus(s.claims[i], time.Now()))
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func (s *claimStore) requestSupplement(w http.ResponseWriter, r *http.Request, id string) {
	var req supplementRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.Question = strings.TrimSpace(req.Question)
	if req.Question == "" || len(req.Question) > 500 {
		writeError(w, http.StatusBadRequest, "补充问题必填，且不超过500字")
		return
	}
	days := req.Days
	if days <= 0 {
		days = 3
	}
	if days > 30 {
		days = 30
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		if req.Version > 0 && req.Version != s.claims[i].Version {
			writeError(w, http.StatusConflict, "数据已被其他操作修改，请刷新后重试")
			return
		}
		now := time.Now()
		nowStr := now.Format(time.RFC3339)
		deadline := now.Add(time.Duration(days) * 24 * time.Hour)
		s.claims[i].Status = "more_info"
		s.claims[i].MoreInfoSubStatus = MoreInfoSubWaitingReply
		s.claims[i].MoreInfoDeadline = deadline.Format(time.RFC3339)
		s.claims[i].HandlerNote = req.Question
		s.claims[i].UpdatedAt = nowStr
		msg := SupplementMessage{
			ID:        genMessageID(nowStr, len(s.claims[i].SupplementMessages)+1, "handler"),
			Role:      "handler",
			Content:   req.Question,
			CreatedAt: nowStr,
		}
		if s.claims[i].SupplementMessages == nil {
			s.claims[i].SupplementMessages = []SupplementMessage{}
		}
		s.claims[i].SupplementMessages = append(s.claims[i].SupplementMessages, msg)
		s.claims[i].Version++
		if err := s.saveLocked(); err != nil {
			writeError(w, http.StatusInternalServerError, "save claim failed")
			return
		}
		writeJSON(w, http.StatusOK, enrichClaimStatus(s.claims[i], time.Now()))
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func (s *claimStore) replySupplement(w http.ResponseWriter, r *http.Request, id string) {
	var req supplementReply
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.Reply = strings.TrimSpace(req.Reply)
	if req.Reply == "" || len(req.Reply) > 500 {
		writeError(w, http.StatusBadRequest, "补充回复必填，且不超过500字")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		if s.claims[i].Status != "more_info" {
			writeError(w, http.StatusBadRequest, "当前申请状态不是补充资料，无法回复")
			return
		}
		if s.claims[i].MoreInfoSubStatus != MoreInfoSubWaitingReply {
			writeError(w, http.StatusBadRequest, "当前状态不是等待回复，已无需再次提交")
			return
		}
		if s.claims[i].MoreInfoDeadline != "" {
			if deadline, err := time.Parse(time.RFC3339, s.claims[i].MoreInfoDeadline); err == nil {
				if now.After(deadline) {
					overdueHours := int(now.Sub(deadline).Hours())
					writeError(w, http.StatusBadRequest, fmt.Sprintf("已超过回复截止时间（超期约 %d 小时），无法提交补充回复，请等待处理人处理", overdueHours))
					return
				}
			}
		}
		if req.Version > 0 && req.Version != s.claims[i].Version {
			writeError(w, http.StatusConflict, "数据已被其他操作修改，请刷新后重试")
			return
		}
		nowStr := time.Now().Format(time.RFC3339)
		msg := SupplementMessage{
			ID:        genMessageID(nowStr, len(s.claims[i].SupplementMessages)+1, "applicant"),
			Role:      "applicant",
			Content:   req.Reply,
			CreatedAt: nowStr,
		}
		if s.claims[i].SupplementMessages == nil {
			s.claims[i].SupplementMessages = []SupplementMessage{}
		}
		s.claims[i].SupplementMessages = append(s.claims[i].SupplementMessages, msg)
		s.claims[i].Status = "pending"
		s.claims[i].MoreInfoSubStatus = MoreInfoSubReplied
		s.claims[i].UpdatedAt = nowStr
		s.claims[i].Version++
		if err := s.saveLocked(); err != nil {
			writeError(w, http.StatusInternalServerError, "save claim failed")
			return
		}
		writeJSON(w, http.StatusOK, enrichClaimStatus(s.claims[i], time.Now()))
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func (s *claimStore) forceReject(w http.ResponseWriter, r *http.Request, id string) {
	var req forceRejectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Reason == "" || len(req.Reason) > 300 {
		writeError(w, http.StatusBadRequest, "强制驳回原因必填，且不超过300字")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for i := range s.claims {
		if s.claims[i].ID != id {
			continue
		}
		if s.claims[i].Status != "more_info" {
			writeError(w, http.StatusBadRequest, "当前申请状态不是补充资料，无法强制驳回")
			return
		}
		if s.claims[i].MoreInfoSubStatus != MoreInfoSubWaitingReply {
			writeError(w, http.StatusBadRequest, "申请人已回复，请重新进入待处理列表审核")
			return
		}
		if s.claims[i].MoreInfoDeadline != "" {
			if deadline, err := time.Parse(time.RFC3339, s.claims[i].MoreInfoDeadline); err == nil {
				if now.Before(deadline) {
					remaining := time.Until(deadline)
					hours := int(remaining.Hours())
					writeError(w, http.StatusBadRequest, fmt.Sprintf("尚未超期，还有约 %d 小时截止，请耐心等待或直接通过常规驳回", hours))
					return
				}
			}
		}
		if req.Version > 0 && req.Version != s.claims[i].Version {
			writeError(w, http.StatusConflict, "数据已被其他操作修改，请刷新后重试")
			return
		}
		nowStr := now.Format(time.RFC3339)
		msg := SupplementMessage{
			ID:        genMessageID(nowStr, len(s.claims[i].SupplementMessages)+1, "handler"),
			Role:      "handler",
			Content:   "[超期强制驳回] " + req.Reason,
			CreatedAt: nowStr,
		}
		if s.claims[i].SupplementMessages == nil {
			s.claims[i].SupplementMessages = []SupplementMessage{}
		}
		s.claims[i].SupplementMessages = append(s.claims[i].SupplementMessages, msg)
		s.claims[i].Status = "rejected"
		s.claims[i].ApprovedAmount = 0
		s.claims[i].HandlerNote = req.Reason
		s.claims[i].MoreInfoSubStatus = ""
		s.claims[i].MoreInfoDeadline = ""
		s.claims[i].UpdatedAt = nowStr
		s.claims[i].Version++
		if err := s.saveLocked(); err != nil {
			writeError(w, http.StatusInternalServerError, "save claim failed")
			return
		}
		writeJSON(w, http.StatusOK, enrichClaimStatus(s.claims[i], time.Now()))
		return
	}
	writeError(w, http.StatusNotFound, "claim not found")
}

func validateCreateRequest(req createClaimRequest) error {
	if len(req.ShipmentNo) < 4 || len(req.ShipmentNo) > 40 {
		return errors.New("shipment number must be 4 to 40 characters")
	}
	if req.StoreName == "" || len(req.StoreName) > 80 {
		return errors.New("store name is required and must be within 80 characters")
	}
	if req.ContactName == "" || len(req.ContactName) > 40 {
		return errors.New("contact name is required and must be within 40 characters")
	}
	if !validEventTypes[req.EventType] {
		return errors.New("invalid event type")
	}
	if req.TemperatureCelsius < -40 || req.TemperatureCelsius > 40 {
		return errors.New("temperature must be between -40 and 40")
	}
	if req.RequestedAmount <= 0 || req.RequestedAmount > 100000 {
		return errors.New("requested amount must be between 0 and 100000")
	}
	if len(req.Description) < 8 || len(req.Description) > 500 {
		return errors.New("description must be 8 to 500 characters")
	}
	return nil
}

func validateResolveRequest(req resolveClaimRequest) error {
	if !validStatuses[req.Status] || req.Status == "pending" {
		return errors.New("status must be approved, rejected, or more_info")
	}
	if req.HandlerNote == "" || len(req.HandlerNote) > 300 {
		return errors.New("handler note is required and must be within 300 characters")
	}
	if req.Status == "approved" {
		if req.ApprovedAmount <= 0 || req.ApprovedAmount > 100000 {
			return errors.New("approved amount must be between 0 and 100000")
		}
		return nil
	}
	if req.ApprovedAmount != 0 {
		return errors.New("approved amount must be 0 unless approved")
	}
	return nil
}

func (s *claimStore) saveLocked() error {
	content, err := json.MarshalIndent(s.claims, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, content, 0644)
}

func seedClaims() []Claim {
	now := time.Now().Add(-2 * time.Hour)
	nowStr := now.Format(time.RFC3339)
	return []Claim{
		{
			ID:                 "CLM-" + now.Format("20060102") + "-0001",
			ShipmentNo:         "SHIP-DEMO-001",
			StoreName:          "Demo Store",
			ContactName:        "Demo Contact",
			EventType:          "temperature",
			TemperatureCelsius: 9.8,
			RequestedAmount:    860,
			Description:        "Frozen goods arrived above agreed temperature for 42 minutes.",
			Status:             "pending",
			ApprovedAmount:     0,
			HandlerNote:        "",
			CreatedAt:          nowStr,
			UpdatedAt:          nowStr,
			SupplementMessages: []SupplementMessage{},
			Version:            1,
		},
	}
}

func nextClaimID(now string, seq int) string {
	parsed, err := time.Parse(time.RFC3339, now)
	if err != nil {
		parsed = time.Now()
	}
	return fmt.Sprintf("CLM-%s-%04d", parsed.Format("20060102"), seq)
}

func genMessageID(now string, seq int, role string) string {
	parsed, err := time.Parse(time.RFC3339, now)
	if err != nil {
		parsed = time.Now()
	}
	return fmt.Sprintf("MSG-%s-%s-%04d", parsed.Format("20060102150405"), role, seq)
}

func normalizeKey(value string) string {
	return strings.TrimSpace(strings.ToLower(value))
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.String())
		next.ServeHTTP(w, r)
	})
}
