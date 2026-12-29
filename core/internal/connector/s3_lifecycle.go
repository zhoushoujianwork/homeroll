package connector

import (
	"bytes"
	"context"
	"crypto/md5" // Content-MD5 required by OSS/S3 PutBucketLifecycle & RestoreObject
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/zhoushoujianwork/homeroll/core/internal/domain"
)

var lifecycleTierOrder = map[string]int{
	"IA":              1,
	"Archive":         2,
	"ColdArchive":     3,
	"DeepColdArchive": 4,
}

// CanonicalStorageClass normalizes a supported OSS/S3 storage class name.
func CanonicalStorageClass(sc string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(sc)) {
	case "", "standard":
		return "Standard", true
	case "ia", "standard_ia":
		return "IA", true
	case "archive":
		return "Archive", true
	case "coldarchive", "cold_archive":
		return "ColdArchive", true
	case "deepcoldarchive", "deep_cold_archive":
		return "DeepColdArchive", true
	case "auto_by_age":
		return "auto_by_age", true
	default:
		return "", false
	}
}

// ValidateLifecycleRules validates tiering rules for Aliyun OSS / S3 lifecycle management
// and returns billing/restoration warnings.
func ValidateLifecycleRules(rules []domain.CloudTierRule) ([]string, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(rules))
	normalized := make([]domain.CloudTierRule, 0, len(rules))
	for _, r := range rules {
		sc := strings.TrimSpace(r.StorageClass)
		if _, ok := lifecycleTierOrder[sc]; !ok {
			return nil, fmt.Errorf("unsupported lifecycle storage class %q (allowed: IA, Archive, ColdArchive, DeepColdArchive)", r.StorageClass)
		}
		if r.AfterDays < 1 {
			return nil, fmt.Errorf("lifecycle rule for %s must have after_days >= 1", sc)
		}
		if seen[sc] {
			return nil, fmt.Errorf("duplicate lifecycle rule for storage class %s", sc)
		}
		seen[sc] = true
		normalized = append(normalized, domain.CloudTierRule{AfterDays: r.AfterDays, StorageClass: sc})
	}
	sort.Slice(normalized, func(i, j int) bool {
		return lifecycleTierOrder[normalized[i].StorageClass] < lifecycleTierOrder[normalized[j].StorageClass]
	})
	for i := 1; i < len(normalized); i++ {
		if normalized[i].AfterDays <= normalized[i-1].AfterDays {
			return nil, fmt.Errorf("colder storage class %s (%d days) must transition strictly after %s (%d days)",
				normalized[i].StorageClass, normalized[i].AfterDays, normalized[i-1].StorageClass, normalized[i-1].AfterDays)
		}
	}

	var warnings []string
	if seen["IA"] {
		warnings = append(warnings, "IA（低频访问）最低存储计费周期为 30 天，提前删除或转冷将按 30 天补足费用。")
	}
	if seen["Archive"] {
		warnings = append(warnings, "Archive（归档存储）最低存储计费周期为 60 天，读取原图前需先解冻（约 1 分钟）。")
	}
	if seen["ColdArchive"] || seen["DeepColdArchive"] {
		warnings = append(warnings, "ColdArchive / DeepColdArchive（冷归档）最低存储计费周期为 180 天，解冻耗时 1~48 小时且存在取回费用；请确保本地低清预览已缓存。")
	}
	return warnings, nil
}

type S3LifecycleTransition struct {
	Days         int    `json:"days,omitempty" xml:"Days,omitempty"`
	Date         string `json:"date,omitempty" xml:"Date,omitempty"`
	StorageClass string `json:"storage_class" xml:"StorageClass"`
}

type S3LifecycleRemoteRule struct {
	ID                string                  `json:"id"`
	Prefix            string                  `json:"prefix"`
	Status            string                  `json:"status"`
	Transitions       []S3LifecycleTransition `json:"transitions,omitempty"`
	ManagedByHomeRoll bool                    `json:"managed_by_homeroll"`
	RawXML            string                  `json:"-"`
}

type xmlLifecycleConfig struct {
	XMLName xml.Name          `xml:"LifecycleConfiguration"`
	Rules   []xmlLifecycleRaw `xml:"Rule"`
}

type xmlLifecycleRaw struct {
	InnerXML string `xml:",innerxml"`
}

type xmlLifecycleRuleParsed struct {
	ID          string                  `xml:"ID"`
	Prefix      string                  `xml:"Prefix"`
	Filter      *xmlLifecycleFilter     `xml:"Filter"`
	Status      string                  `xml:"Status"`
	Transitions []S3LifecycleTransition `xml:"Transition"`
}

type xmlLifecycleFilter struct {
	Prefix string `xml:"Prefix"`
}

func buildS3BucketSubresourceURL(cfg CloudSyncConfig, subresource string) (string, error) {
	u, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil {
		return "", fmt.Errorf("invalid endpoint: %w", err)
	}
	if cfg.PathStyle {
		u.Path = "/" + cfg.Bucket
	} else {
		u.Host = cfg.Bucket + "." + u.Host
		u.Path = "/"
	}
	u.RawQuery = subresource
	return u.String(), nil
}

// GetS3BucketLifecycle fetches existing bucket lifecycle rules via GET /?lifecycle.
// HTTP 404 (NoSuchLifecycle) returns an empty slice and nil error.
func GetS3BucketLifecycle(ctx context.Context, cfg CloudSyncConfig) ([]S3LifecycleRemoteRule, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := ArchiveS3Location(cfg); err != nil {
		return nil, err
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	client := s3Client(cfg.HTTPClient, 30*time.Second)

	targetURL, err := buildS3BucketSubresourceURL(cfg, "lifecycle")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	signCloudGetRequest(req, cfg, time.Now().UTC())

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET bucket lifecycle failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return []S3LifecycleRemoteRule{}, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET bucket lifecycle failed (HTTP %d)", resp.StatusCode)
	}

	var parsed xmlLifecycleConfig
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("parse lifecycle xml: %w", err)
	}
	out := make([]S3LifecycleRemoteRule, 0, len(parsed.Rules))
	for _, raw := range parsed.Rules {
		var r xmlLifecycleRuleParsed
		_ = xml.Unmarshal([]byte("<Rule>"+raw.InnerXML+"</Rule>"), &r)
		prefix := r.Prefix
		if prefix == "" && r.Filter != nil {
			prefix = r.Filter.Prefix
		}
		out = append(out, S3LifecycleRemoteRule{
			ID:                strings.TrimSpace(r.ID),
			Prefix:            prefix,
			Status:            strings.TrimSpace(r.Status),
			Transitions:       r.Transitions,
			ManagedByHomeRoll: strings.HasPrefix(strings.TrimSpace(r.ID), "homeroll-lifecycle-"),
			RawXML:            raw.InnerXML,
		})
	}
	return out, nil
}

// BuildS3LifecycleXML merges external non-HomeRoll rules (untouched) with HomeRoll's single
// managed rule ("homeroll-lifecycle-archive") scoped strictly to `<archivePrefix>/` so
// `homeroll-thumbs/` and `homeroll-sync/` are never transitioned to cold storage.
func BuildS3LifecycleXML(existingExternal []S3LifecycleRemoteRule, desired []domain.CloudTierRule, archivePrefix string) (string, error) {
	if _, err := ValidateLifecycleRules(desired); err != nil {
		return "", err
	}
	normPrefix := strings.Trim(strings.TrimSpace(archivePrefix), "/")
	if normPrefix == "" {
		normPrefix = "homeroll-archive"
	}
	if strings.Contains(normPrefix, "homeroll-thumbs") || strings.Contains(normPrefix, "homeroll-sync") {
		return "", errors.New("lifecycle archive prefix must never target homeroll-thumbs or homeroll-sync")
	}
	scopedPrefix := normPrefix + "/"

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString("<LifecycleConfiguration>\n")

	for _, ext := range existingExternal {
		if ext.ManagedByHomeRoll || strings.HasPrefix(strings.TrimSpace(ext.ID), "homeroll-lifecycle-") {
			continue
		}
		if strings.TrimSpace(ext.RawXML) != "" {
			b.WriteString("  <Rule>")
			b.WriteString(ext.RawXML)
			b.WriteString("</Rule>\n")
			continue
		}
		b.WriteString("  <Rule>\n")
		if ext.ID != "" {
			b.WriteString("    <ID>")
			_ = xml.EscapeText(&b, []byte(ext.ID))
			b.WriteString("</ID>\n")
		}
		b.WriteString("    <Prefix>")
		_ = xml.EscapeText(&b, []byte(ext.Prefix))
		b.WriteString("</Prefix>\n")
		status := ext.Status
		if status == "" {
			status = "Enabled"
		}
		b.WriteString("    <Status>")
		_ = xml.EscapeText(&b, []byte(status))
		b.WriteString("</Status>\n")
		for _, tr := range ext.Transitions {
			b.WriteString("    <Transition>\n")
			if tr.Days > 0 {
				fmt.Fprintf(&b, "      <Days>%d</Days>\n", tr.Days)
			} else if tr.Date != "" {
				b.WriteString("      <Date>")
				_ = xml.EscapeText(&b, []byte(tr.Date))
				b.WriteString("</Date>\n")
			}
			b.WriteString("      <StorageClass>")
			_ = xml.EscapeText(&b, []byte(tr.StorageClass))
			b.WriteString("</StorageClass>\n")
			b.WriteString("    </Transition>\n")
		}
		b.WriteString("  </Rule>\n")
	}

	if len(desired) > 0 {
		sorted := append([]domain.CloudTierRule(nil), desired...)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].AfterDays < sorted[j].AfterDays
		})
		b.WriteString("  <Rule>\n")
		b.WriteString("    <ID>homeroll-lifecycle-archive</ID>\n")
		b.WriteString("    <Prefix>")
		_ = xml.EscapeText(&b, []byte(scopedPrefix))
		b.WriteString("</Prefix>\n")
		b.WriteString("    <Status>Enabled</Status>\n")
		for _, rule := range sorted {
			b.WriteString("    <Transition>\n")
			fmt.Fprintf(&b, "      <Days>%d</Days>\n", rule.AfterDays)
			b.WriteString("      <StorageClass>")
			_ = xml.EscapeText(&b, []byte(rule.StorageClass))
			b.WriteString("</StorageClass>\n")
			b.WriteString("    </Transition>\n")
		}
		b.WriteString("  </Rule>\n")
	}

	b.WriteString("</LifecycleConfiguration>\n")
	return b.String(), nil
}

// PutS3BucketLifecycle applies a lifecycle configuration XML document via PUT /?lifecycle
// with Content-MD5 and OSS4-HMAC-SHA256 (on Aliyun OSS) or AWS4-HMAC-SHA256 (on S3).
func PutS3BucketLifecycle(ctx context.Context, cfg CloudSyncConfig, xmlBody string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := ArchiveS3Location(cfg); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return errors.New("S3 credentials are required")
	}
	if strings.TrimSpace(xmlBody) == "" {
		return errors.New("lifecycle XML body is required")
	}
	if cfg.Region == "" {
		cfg.Region = "oss-cn-hangzhou"
	}
	client := s3Client(cfg.HTTPClient, 30*time.Second)

	targetURL, err := buildS3BucketSubresourceURL(cfg, "lifecycle")
	if err != nil {
		return err
	}
	payload := []byte(xmlBody)
	md5Sum := md5.Sum(payload)
	contentMD5 := base64.StdEncoding.EncodeToString(md5Sum[:])

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(payload))
	req.Header.Set("Content-Type", "application/xml")
	req.Header.Set("Content-MD5", contentMD5)

	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		ossRegion := normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region)
		signAliyunOSSV4WithHeaders(req, cfg.Bucket, ossRegion, cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", time.Now().UTC())
	} else {
		signS3V4WithPayload(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, payload, time.Now().UTC())
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("PUT bucket lifecycle failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("PUT bucket lifecycle failed (HTTP %d)", resp.StatusCode)
	}
	return nil
}

// BuildRestoreObjectXML builds and validates the <RestoreRequest> XML body for Archive,
// ColdArchive, or DeepColdArchive objects.
func BuildRestoreObjectXML(storageClass, tier string, days int) (string, string, int, error) {
	sc := strings.ToLower(strings.TrimSpace(storageClass))
	if days <= 0 {
		days = 3
	}

	switch sc {
	case "archive":
		if days < 1 || days > 7 {
			return "", "", 0, errors.New("Archive restore days must be between 1 and 7")
		}
		xmlBody := fmt.Sprintf("<RestoreRequest>\n  <Days>%d</Days>\n</RestoreRequest>\n", days)
		return xmlBody, "", days, nil

	case "deepcoldarchive", "deep_cold_archive", "deep_archive":
		if days < 1 || days > 30 {
			return "", "", 0, errors.New("DeepColdArchive restore days must be between 1 and 30")
		}
		normTier := strings.TrimSpace(tier)
		switch strings.ToLower(normTier) {
		case "", "standard", "bulk":
			// DeepColdArchive allows ONLY Standard or Expedited; normalize Bulk -> Standard.
			normTier = "Standard"
		case "expedited":
			normTier = "Expedited"
		default:
			return "", "", 0, fmt.Errorf("unsupported DeepColdArchive restore tier %q (allowed: Standard, Expedited)", tier)
		}
		xmlBody := fmt.Sprintf("<RestoreRequest>\n  <Days>%d</Days>\n  <JobParameters>\n    <Tier>%s</Tier>\n  </JobParameters>\n</RestoreRequest>\n", days, normTier)
		return xmlBody, normTier, days, nil

	default:
		// ColdArchive / Glacier / other cold classes
		if days < 1 || days > 30 {
			return "", "", 0, errors.New("ColdArchive restore days must be between 1 and 30")
		}
		normTier := strings.TrimSpace(tier)
		switch strings.ToLower(normTier) {
		case "", "standard":
			normTier = "Standard"
		case "expedited":
			normTier = "Expedited"
		case "bulk":
			normTier = "Bulk"
		default:
			return "", "", 0, fmt.Errorf("unsupported ColdArchive restore tier %q (allowed: Expedited, Standard, Bulk)", tier)
		}
		xmlBody := fmt.Sprintf("<RestoreRequest>\n  <Days>%d</Days>\n  <JobParameters>\n    <Tier>%s</Tier>\n  </JobParameters>\n</RestoreRequest>\n", days, normTier)
		return xmlBody, normTier, days, nil
	}
}

// DefaultCloudRegion preserves explicit regions and the legacy S3 fallback.
// Native OSS signing must use the bucket region, including on preview requests.
func DefaultCloudRegion(cfg *CloudSyncConfig) {
	if strings.TrimSpace(cfg.Region) != "" {
		return
	}
	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		cfg.Region = "oss-" + normalizeAliyunOSSRegion(cfg.Endpoint, "")
		return
	}
	cfg.Region = "oss-cn-hangzhou"
}

// Only return known error codes. Provider messages can contain credentials or signing details.
func restoreForbidden(body []byte, oss bool) error {
	var detail struct{ Code string }
	if xml.Unmarshal(body, &detail) != nil {
		detail.Code = ""
	}
	const prefix = "restore object failed (HTTP 403)"
	switch detail.Code {
	case "AccessDenied":
		if oss {
			return errors.New(prefix + " AccessDenied：请检查当前 RAM 身份对该对象的 oss:RestoreObject 权限及显式拒绝策略")
		}
		return errors.New(prefix + " AccessDenied：请检查该对象的 s3:RestoreObject 权限及显式拒绝策略")
	case "SignatureDoesNotMatch":
		return errors.New(prefix + " SignatureDoesNotMatch：请核对 Endpoint、地域和签名凭据")
	case "InvalidAccessKeyId":
		return errors.New(prefix + " InvalidAccessKeyId：请检查访问密钥是否有效")
	case "RequestTimeTooSkewed":
		return errors.New(prefix + " RequestTimeTooSkewed：请校准系统时间")
	default:
		return errors.New(prefix + "：请检查解冻权限、地域和访问凭据")
	}
}

// RestoreS3Object sends POST /<key>?restore to thaw an Archive, ColdArchive, or DeepColdArchive object.
// HTTP 200 returns alreadyRestored=true; HTTP 202 returns alreadyRestored=false (restore initiated).
func RestoreS3Object(ctx context.Context, cfg CloudSyncConfig, key, storageClass, tier string, days int) (alreadyRestored bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := ArchiveS3Location(cfg); err != nil {
		return false, err
	}
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return false, errors.New("S3 credentials are required")
	}
	cleanKey := strings.TrimPrefix(strings.TrimSpace(key), "/")
	if cleanKey == "" {
		return false, errors.New("object key is required")
	}
	DefaultCloudRegion(&cfg)

	xmlBody, _, _, err := BuildRestoreObjectXML(storageClass, tier, days)
	if err != nil {
		return false, err
	}

	objURL, err := buildS3ObjectURL(cfg, cleanKey)
	if err != nil {
		return false, err
	}
	u, err := url.Parse(objURL)
	if err != nil {
		return false, err
	}
	u.RawQuery = "restore"

	payload := []byte(xmlBody)
	md5Sum := md5.Sum(payload)
	contentMD5 := base64.StdEncoding.EncodeToString(md5Sum[:])

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	req.ContentLength = int64(len(payload))
	req.Header.Set("Content-Type", "application/xml")
	req.Header.Set("Content-MD5", contentMD5)

	if isAliyunOSSEndpoint(cfg.Endpoint) && !cfg.PathStyle {
		ossRegion := normalizeAliyunOSSRegion(cfg.Endpoint, cfg.Region)
		signAliyunOSSV4WithHeaders(req, cfg.Bucket, ossRegion, cfg.AccessKeyID, cfg.SecretAccessKey, "UNSIGNED-PAYLOAD", time.Now().UTC())
	} else {
		signS3V4WithPayload(req, cfg.Region, cfg.AccessKeyID, cfg.SecretAccessKey, payload, time.Now().UTC())
	}

	client := s3Client(cfg.HTTPClient, 30*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("restore object request failed: %w", err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusAccepted:
		return false, nil
	case http.StatusForbidden:
		return false, restoreForbidden(body, isAliyunOSSEndpoint(cfg.Endpoint))
	case http.StatusConflict:
		if strings.Contains(string(body), "RestoreAlreadyInProgress") {
			return false, nil
		}
		return false, fmt.Errorf("restore object conflict (HTTP 409)")
	default:
		return false, fmt.Errorf("restore object failed (HTTP %d)", resp.StatusCode)
	}
}
