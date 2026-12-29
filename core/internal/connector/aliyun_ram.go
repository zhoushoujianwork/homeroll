package connector

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
	"github.com/zhoushoujianwork/rollmori/core/internal/ledger"
)

const (
	DefaultAliyunRAMBaseURL = "https://ram.aliyuncs.com"
	DefaultAliyunSTSBaseURL = "https://sts.aliyuncs.com"

	aliyunRAMAPIVersion = "2015-05-01"
	aliyunSTSAPIVersion = "2015-04-01"

	AliyunModeReadOnly   = "readonly"
	AliyunModeBackupFull = "backup_full"
)

// AliyunCLIProfileSummary is a safe, secret-free summary of a local ~/.aliyun/config.json AK profile.
type AliyunCLIProfileSummary struct {
	Name          string `json:"name"`
	Region        string `json:"region,omitempty"`
	IsCurrent     bool   `json:"is_current"`
	AccessKeyHint string `json:"access_key_hint"`
}

// AliyunProvisionRequest configures dry-run preview or confirmed creation of a least-privilege
// Aliyun RAM sub-account and custom OSS policy (with explicit Deny on DeleteObject/DeleteBucket).
type AliyunProvisionRequest struct {
	Bucket               string `json:"bucket"`
	Endpoint             string `json:"endpoint,omitempty"`
	Region               string `json:"region,omitempty"`
	Prefix               string `json:"prefix,omitempty"`
	PathStyle            bool   `json:"path_style,omitempty"`
	Mode                 string `json:"mode,omitempty"`          // "readonly" (default) | "backup_full"
	AllowRestore         *bool  `json:"allow_restore,omitempty"` // defaults to true only in backup_full
	DeviceLabel          string `json:"device_label,omitempty"`
	AliyunProfile        string `json:"aliyun_profile,omitempty"`
	AdminAccessKeyID     string `json:"admin_access_key_id,omitempty"`
	AdminSecretAccessKey string `json:"admin_secret_access_key,omitempty"`
	SaveToLocalVault     *bool  `json:"save_to_local_vault,omitempty"` // default true when export_bundle_path == ""
	ExportBundlePath     string `json:"export_bundle_path,omitempty"`
	BundlePassphrase     string `json:"bundle_passphrase,omitempty"`
	Confirm              bool   `json:"confirm,omitempty"`

	// Test/override fields (never serialized or accepted via JSON)
	AliyunConfigPath string       `json:"-"`
	RAMBaseURL       string       `json:"-"`
	STSBaseURL       string       `json:"-"`
	HTTPClient       *http.Client `json:"-"`
}

// AliyunProvisionResult reports preview or applied least-privilege provisioning state.
// NEVER contains raw AccessKeySecret or full AccessKeyID.
type AliyunProvisionResult struct {
	Applied            bool     `json:"applied"`
	CanAutoProvision   bool     `json:"can_auto_provision"`
	CallerIdentityARN  string   `json:"caller_identity_arn,omitempty"`
	CallerProfile      string   `json:"caller_profile,omitempty"`
	PermissionReason   string   `json:"permission_reason,omitempty"`
	Bucket             string   `json:"bucket"`
	Endpoint           string   `json:"endpoint"`
	Region             string   `json:"region"`
	Prefix             string   `json:"prefix,omitempty"`
	Mode               string   `json:"mode"`
	AllowRestore       bool     `json:"allow_restore"`
	DeviceLabel        string   `json:"device_label,omitempty"`
	RAMUserName        string   `json:"ram_user_name"`
	PolicyName         string   `json:"policy_name"`
	PolicyDocumentJSON string   `json:"policy_document_json"`
	UserExisted        bool     `json:"user_existed,omitempty"`
	PolicyExisted      bool     `json:"policy_existed,omitempty"`
	AccessKeyHint      string   `json:"access_key_hint,omitempty"`
	SavedToVault       bool     `json:"saved_to_vault"`
	VaultBackend       string   `json:"vault_backend,omitempty"`
	ExportedBundlePath string   `json:"exported_bundle_path,omitempty"`
	ManualCLICommands  []string `json:"manual_cli_commands,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

var (
	aliyunConfigPathOverrideMu sync.RWMutex
	aliyunConfigPathOverride   string
)

// SetAliyunConfigPathForTest overrides ~/.aliyun/config.json lookup for hermetic tests.
func SetAliyunConfigPathForTest(path string) func() {
	aliyunConfigPathOverrideMu.Lock()
	prev := aliyunConfigPathOverride
	aliyunConfigPathOverride = path
	aliyunConfigPathOverrideMu.Unlock()
	return func() {
		aliyunConfigPathOverrideMu.Lock()
		aliyunConfigPathOverride = prev
		aliyunConfigPathOverrideMu.Unlock()
	}
}

func resolveAliyunConfigPath(explicit string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return p
	}
	aliyunConfigPathOverrideMu.RLock()
	ov := strings.TrimSpace(aliyunConfigPathOverride)
	aliyunConfigPathOverrideMu.RUnlock()
	if ov != "" {
		return ov
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(".", ".aliyun", "config.json")
	}
	return filepath.Join(home, ".aliyun", "config.json")
}

type aliyunCLIConfigFile struct {
	Current  string `json:"current"`
	Profiles []struct {
		Name            string `json:"name"`
		Mode            string `json:"mode"`
		AccessKeyID     string `json:"access_key_id"`
		AccessKeySecret string `json:"access_key_secret"`
		RegionID        string `json:"region_id"`
	} `json:"profiles"`
}

func readAliyunCLIConfig(configPath string) (aliyunCLIConfigFile, bool, error) {
	p := resolveAliyunConfigPath(configPath)
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return aliyunCLIConfigFile{}, false, nil
		}
		return aliyunCLIConfigFile{}, false, err
	}
	var cfg aliyunCLIConfigFile
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return aliyunCLIConfigFile{}, false, fmt.Errorf("parse aliyun config: %w", err)
	}
	return cfg, true, nil
}

// DiscoverAliyunCLIProfiles lists AK profiles configured in ~/.aliyun/config.json without exposing secrets.
func DiscoverAliyunCLIProfiles(configPath string) ([]AliyunCLIProfileSummary, error) {
	cfg, exists, err := readAliyunCLIConfig(configPath)
	if err != nil || !exists {
		return []AliyunCLIProfileSummary{}, err
	}
	out := make([]AliyunCLIProfileSummary, 0, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		mode := strings.TrimSpace(p.Mode)
		if mode != "" && !strings.EqualFold(mode, "AK") {
			continue
		}
		ak := strings.TrimSpace(p.AccessKeyID)
		sk := strings.TrimSpace(p.AccessKeySecret)
		name := strings.TrimSpace(p.Name)
		if name == "" || ak == "" || sk == "" {
			continue
		}
		out = append(out, AliyunCLIProfileSummary{
			Name:          name,
			Region:        strings.TrimSpace(p.RegionID),
			IsCurrent:     name == strings.TrimSpace(cfg.Current),
			AccessKeyHint: MaskAccessKeyID(ak),
		})
	}
	return out, nil
}

// LoadAliyunCLIProfileCredentials loads raw AK/SK from ~/.aliyun/config.json strictly in memory inside Core.
func LoadAliyunCLIProfileCredentials(configPath, profileName string) (ak, sk, region, resolvedName string, err error) {
	cfg, exists, err := readAliyunCLIConfig(configPath)
	if err != nil {
		return "", "", "", "", err
	}
	if !exists {
		return "", "", "", "", os.ErrNotExist
	}
	want := strings.TrimSpace(profileName)
	current := strings.TrimSpace(cfg.Current)
	var fallbackIdx = -1
	var currentIdx = -1
	for i, p := range cfg.Profiles {
		mode := strings.TrimSpace(p.Mode)
		if mode != "" && !strings.EqualFold(mode, "AK") {
			continue
		}
		if strings.TrimSpace(p.AccessKeyID) == "" || strings.TrimSpace(p.AccessKeySecret) == "" {
			continue
		}
		name := strings.TrimSpace(p.Name)
		if want != "" {
			if name == want {
				return strings.TrimSpace(p.AccessKeyID), strings.TrimSpace(p.AccessKeySecret), strings.TrimSpace(p.RegionID), name, nil
			}
			continue
		}
		if fallbackIdx == -1 {
			fallbackIdx = i
		}
		if current != "" && name == current {
			currentIdx = i
		}
	}
	if want != "" {
		return "", "", "", "", fmt.Errorf("aliyun profile %q not found or missing AK credentials", want)
	}
	idx := currentIdx
	if idx < 0 {
		idx = fallbackIdx
	}
	if idx < 0 {
		return "", "", "", "", errors.New("no AK profile found in ~/.aliyun/config.json")
	}
	p := cfg.Profiles[idx]
	return strings.TrimSpace(p.AccessKeyID), strings.TrimSpace(p.AccessKeySecret), strings.TrimSpace(p.RegionID), strings.TrimSpace(p.Name), nil
}

type aliyunPolicyStatement struct {
	Effect   string   `json:"Effect"`
	Action   []string `json:"Action"`
	Resource []string `json:"Resource"`
}

type aliyunPolicyDoc struct {
	Version   string                  `json:"Version"`
	Statement []aliyunPolicyStatement `json:"Statement"`
}

// BuildAliyunOSSPolicyDocument generates a least-privilege Aliyun RAM policy JSON document
// scoped strictly to a single OSS bucket, always including an explicit Deny statement
// blocking oss:DeleteObject, oss:DeleteMultipleObjects, and oss:DeleteBucket.
func BuildAliyunOSSPolicyDocument(bucket, mode string, allowRestore bool) (string, error) {
	b := strings.TrimSpace(bucket)
	if b == "" || len(b) > 63 {
		return "", errors.New("valid OSS bucket name is required")
	}
	for _, label := range strings.Split(b, ".") {
		if !bucketLabel.MatchString(label) {
			return "", errors.New("invalid OSS bucket name")
		}
	}
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		m = AliyunModeReadOnly
	}

	var allowActions []string
	switch m {
	case AliyunModeReadOnly:
		allowActions = []string{
			"oss:ListObjects",
			"oss:GetBucketInfo",
			"oss:GetBucketLocation",
			"oss:GetObjectMeta",
			"oss:HeadObject",
			"oss:GetBucketLifecycle",
		}
	case AliyunModeBackupFull:
		allowActions = []string{
			"oss:ListObjects",
			"oss:GetBucketInfo",
			"oss:GetBucketLocation",
			"oss:GetObjectMeta",
			"oss:HeadObject",
			"oss:GetBucketLifecycle",
			"oss:PutBucketLifecycle",
			"oss:PutObject",
			"oss:AbortMultipartUpload",
			"oss:ListParts",
			"oss:GetObject",
		}
		if allowRestore {
			allowActions = append(allowActions, "oss:RestoreObject")
		}
	default:
		return "", fmt.Errorf("unsupported permission mode %q (must be readonly or backup_full)", mode)
	}

	resources := []string{
		"acs:oss:*:*:" + b,
		"acs:oss:*:*:" + b + "/*",
	}
	doc := aliyunPolicyDoc{
		Version: "1",
		Statement: []aliyunPolicyStatement{
			{
				Effect:   "Allow",
				Action:   allowActions,
				Resource: resources,
			},
			{
				Effect: "Deny",
				Action: []string{
					"oss:DeleteObject",
					"oss:DeleteMultipleObjects",
					"oss:DeleteBucket",
				},
				Resource: resources,
			},
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func sanitizeAliyunIdentifier(s string, lower bool) string {
	s = strings.TrimSpace(s)
	if lower {
		s = strings.ToLower(s)
	}
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if isAlphaNum {
			b.WriteRune(r)
			prevDash = false
		} else if r == '-' || r == '_' || r == '.' || r == ' ' {
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// BuildAliyunRAMNames constructs deterministic, valid Aliyun RAM user and policy names (<= 64 chars each).
func BuildAliyunRAMNames(bucket, mode, deviceLabel string, allowRestore bool) (userName, policyName string) {
	bSlug := sanitizeAliyunIdentifier(bucket, true)
	if bSlug == "" {
		bSlug = "bucket"
	}
	dSlug := sanitizeAliyunIdentifier(deviceLabel, true)

	// UserName: homeroll-oss-<bucket>[-<device>], <= 64 chars.
	const userPrefix = "homeroll-oss-"
	if dSlug != "" {
		if len(dSlug) > 20 {
			dSlug = strings.TrimRight(dSlug[:20], "-")
		}
		maxBucket := 64 - len(userPrefix) - 1 - len(dSlug)
		bPart := bSlug
		if len(bPart) > maxBucket {
			bPart = strings.TrimRight(bPart[:maxBucket], "-")
		}
		userName = userPrefix + bPart + "-" + dSlug
	} else {
		maxBucket := 64 - len(userPrefix)
		bPart := bSlug
		if len(bPart) > maxBucket {
			bPart = strings.TrimRight(bPart[:maxBucket], "-")
		}
		userName = userPrefix + bPart
	}
	if len(userName) > 64 {
		userName = strings.TrimRight(userName[:64], "-")
	}

	// Policies are shared by devices. Never overwrite the mixed legacy BackupNoDelete
	// policy or a policy granting a different restore permission.
	const policyPrefix = "HomeRollOSS-"
	policySuffix := "-ReadOnly"
	if strings.EqualFold(strings.TrimSpace(mode), AliyunModeBackupFull) {
		policySuffix = "-BackupNoRestore"
		if allowRestore {
			policySuffix = "-BackupRestore"
		}
	}
	maxPolicyBucket := 64 - len(policyPrefix) - len(policySuffix)
	pBucket := bSlug
	if len(pBucket) > maxPolicyBucket {
		digest := sha256.Sum256([]byte(bucket))
		suffix := "-" + hex.EncodeToString(digest[:6])
		pBucket = strings.TrimRight(pBucket[:maxPolicyBucket-len(suffix)], "-") + suffix
	}
	policyName = policyPrefix + pBucket + policySuffix
	if len(policyName) > 64 {
		policyName = strings.TrimRight(policyName[:64], "-")
	}
	return userName, policyName
}

// SignAliyunRPCRequest computes Aliyun RPC v1 HMAC-SHA1 canonical query string and Base64 signature.
func SignAliyunRPCRequest(method string, params map[string]string, accessKeySecret string) (canonicalQuery string, signature string) {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "Signature" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, awsPercentEncode(k)+"="+awsPercentEncode(params[k]))
	}
	canonicalQuery = strings.Join(parts, "&")
	stringToSign := strings.ToUpper(strings.TrimSpace(method)) + "&" + awsPercentEncode("/") + "&" + awsPercentEncode(canonicalQuery)
	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	signature = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return canonicalQuery, signature
}

type aliyunAPIError struct {
	StatusCode int
	Code       string `json:"Code"`
	Message    string `json:"Message"`
	RequestID  string `json:"RequestId"`
}

func (e *aliyunAPIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("aliyun %s: %s (HTTP %d)", e.Code, e.Message, e.StatusCode)
	}
	return fmt.Sprintf("aliyun api error (HTTP %d): %s", e.StatusCode, e.Message)
}

func isAliyunErrorCode(err error, codes ...string) bool {
	var ae *aliyunAPIError
	if !errors.As(err, &ae) {
		return false
	}
	for _, c := range codes {
		if strings.EqualFold(ae.Code, c) {
			return true
		}
	}
	return false
}

func isAliyunPermissionError(err error) bool {
	var ae *aliyunAPIError
	if !errors.As(err, &ae) {
		return false
	}
	code := strings.ToLower(ae.Code)
	return strings.Contains(code, "nopermission") || strings.Contains(code, "forbidden") || strings.Contains(code, "unauthorized")
}

type aliyunRPCClient struct {
	ramBaseURL string
	stsBaseURL string
	ak         string
	sk         string
	httpClient *http.Client
}

func newAliyunNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *aliyunRPCClient) call(ctx context.Context, baseURL, version, action string, extra map[string]string, out any) error {
	params := map[string]string{
		"Format":           "JSON",
		"Version":          version,
		"AccessKeyId":      c.ak,
		"SignatureMethod":  "HMAC-SHA1",
		"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		"SignatureVersion": "1.0",
		"SignatureNonce":   newAliyunNonce(),
		"Action":           action,
	}
	for k, v := range extra {
		params[k] = v
	}
	canonicalQuery, sig := SignAliyunRPCRequest(http.MethodPost, params, c.sk)
	bodyStr := canonicalQuery + "&Signature=" + awsPercentEncode(sig)

	endpoint := strings.TrimRight(baseURL, "/") + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(bodyStr))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := c.httpClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		ae := &aliyunAPIError{StatusCode: resp.StatusCode}
		if json.Unmarshal(raw, ae) != nil || (ae.Code == "" && ae.Message == "") {
			ae.Message = strings.TrimSpace(string(raw))
		}
		return ae
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("parse aliyun %s response: %w", action, err)
		}
	}
	return nil
}

type stsCallerIdentityResp struct {
	AccountID    string `json:"AccountId"`
	Arn          string `json:"Arn"`
	IdentityType string `json:"IdentityType"`
	PrincipalID  string `json:"PrincipalId"`
	UserID       string `json:"UserId"`
}

type ramListPoliciesForUserResp struct {
	Policies struct {
		Policy []struct {
			PolicyName string `json:"PolicyName"`
			PolicyType string `json:"PolicyType"`
		} `json:"Policy"`
	} `json:"Policies"`
}

type ramListPolicyVersionsResp struct {
	PolicyVersions struct {
		PolicyVersion []struct {
			VersionID        string `json:"VersionId"`
			IsDefaultVersion bool   `json:"IsDefaultVersion"`
			CreateDate       string `json:"CreateDate"`
		} `json:"PolicyVersion"`
	} `json:"PolicyVersions"`
}

type ramCreateAccessKeyResp struct {
	AccessKey struct {
		AccessKeyID     string `json:"AccessKeyId"`
		AccessKeySecret string `json:"AccessKeySecret"`
		Status          string `json:"Status"`
	} `json:"AccessKey"`
}

func normalizeProvisionTarget(req AliyunProvisionRequest, profileRegion string) (endpoint, region, prefix, mode string, err error) {
	mode = strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = AliyunModeReadOnly
	}
	if mode != AliyunModeReadOnly && mode != AliyunModeBackupFull {
		return "", "", "", "", fmt.Errorf("unsupported mode %q (must be readonly or backup_full)", req.Mode)
	}
	endpoint = strings.TrimRight(strings.TrimSpace(req.Endpoint), "/")
	region = strings.TrimSpace(req.Region)
	prefix = strings.TrimSuffix(strings.TrimSpace(req.Prefix), "/")

	if region == "" && endpoint != "" {
		if u, uErr := url.Parse(endpoint); uErr == nil {
			host := strings.ToLower(u.Hostname())
			if first, _, ok := strings.Cut(host, "."); ok && strings.HasPrefix(first, "oss-") {
				region = first
			}
		}
	}
	if region == "" && strings.TrimSpace(profileRegion) != "" {
		r := strings.ToLower(strings.TrimSpace(profileRegion))
		if !strings.HasPrefix(r, "oss-") {
			r = "oss-" + r
		}
		region = r
	}
	if region == "" {
		region = "oss-cn-hangzhou"
	}
	if endpoint == "" {
		ossHostRegion := strings.ToLower(region)
		if !strings.HasPrefix(ossHostRegion, "oss-") {
			ossHostRegion = "oss-" + ossHostRegion
		}
		endpoint = fmt.Sprintf("https://%s.aliyuncs.com", ossHostRegion)
	}

	if _, err := ArchiveS3Location(CloudSyncConfig{
		Endpoint:  endpoint,
		Region:    region,
		Bucket:    strings.TrimSpace(req.Bucket),
		Prefix:    prefix,
		PathStyle: req.PathStyle,
	}); err != nil {
		return "", "", "", "", err
	}
	return endpoint, region, prefix, mode, nil
}

func buildManualAliyunCLICommands(userName, policyName, policyDocJSON string) []string {
	var compactPolicy string
	if m := json.RawMessage(policyDocJSON); len(m) > 0 {
		var buf strings.Builder
		for _, line := range strings.Split(policyDocJSON, "\n") {
			buf.WriteString(strings.TrimSpace(line))
		}
		compactPolicy = buf.String()
	}
	return []string{
		fmt.Sprintf("aliyun ram CreateUser --UserName %s --DisplayName %q", userName, "RollMori OSS ("+userName+")"),
		fmt.Sprintf("aliyun ram CreatePolicy --PolicyName %s --PolicyDocument '%s'", policyName, compactPolicy),
		fmt.Sprintf("aliyun ram AttachPolicyToUser --PolicyType Custom --PolicyName %s --UserName %s", policyName, userName),
		fmt.Sprintf("aliyun ram CreateAccessKey --UserName %s", userName),
	}
}

func resolveAliyunAdminCredentials(req AliyunProvisionRequest) (ak, sk, profileRegion, profileName string, found bool, err error) {
	ak = strings.TrimSpace(req.AdminAccessKeyID)
	sk = strings.TrimSpace(req.AdminSecretAccessKey)
	if ak != "" || sk != "" {
		if ak == "" || sk == "" {
			return "", "", "", "", false, errors.New("both admin_access_key_id and admin_secret_access_key are required")
		}
		return ak, sk, "", "manual-admin", true, nil
	}
	ak, sk, region, resolvedName, lErr := LoadAliyunCLIProfileCredentials(req.AliyunConfigPath, req.AliyunProfile)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) && strings.TrimSpace(req.AliyunProfile) == "" {
			return "", "", "", "", false, nil
		}
		return "", "", "", "", false, lErr
	}
	return ak, sk, region, resolvedName, true, nil
}

func extractRAMUserFromARN(arn string) string {
	if _, after, ok := strings.Cut(arn, ":user/"); ok {
		return strings.TrimSpace(after)
	}
	return ""
}

func checkAliyunCallerPermission(ctx context.Context, client *aliyunRPCClient) (arn string, canAuto bool, reason string, err error) {
	var idResp stsCallerIdentityResp
	if err := client.call(ctx, client.stsBaseURL, aliyunSTSAPIVersion, "GetCallerIdentity", nil, &idResp); err != nil {
		return "", false, fmt.Sprintf("无法验证阿里云调用者身份：%v", err), err
	}
	arn = strings.TrimSpace(idResp.Arn)
	if strings.EqualFold(strings.TrimSpace(idResp.IdentityType), "Account") || strings.HasSuffix(arn, ":root") {
		return arn, true, "", nil
	}
	if strings.EqualFold(strings.TrimSpace(idResp.IdentityType), "RAMUser") {
		callerUser := extractRAMUserFromARN(arn)
		if callerUser == "" {
			return arn, false, "无法从调用者 ARN 解析 RAM 用户名，请使用主账号或拥有 AliyunRAMFullAccess 权限的管理员账号。", nil
		}
		var polResp ramListPoliciesForUserResp
		if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "ListPoliciesForUser", map[string]string{
			"UserName": callerUser,
		}, &polResp); err != nil {
			if isAliyunPermissionError(err) {
				return arn, false, fmt.Sprintf("当前 RAM 用户 %s 缺少 RAM 管理权限（ListPoliciesForUser 被拒绝），无法自动创建最小权限子账号。", callerUser), nil
			}
			return arn, false, fmt.Sprintf("查询 RAM 用户权限失败：%v", err), nil
		}
		for _, p := range polResp.Policies.Policy {
			if strings.EqualFold(p.PolicyName, "AliyunRAMFullAccess") || strings.EqualFold(p.PolicyName, "AdministratorAccess") {
				return arn, true, "", nil
			}
		}
		return arn, false, fmt.Sprintf("当前 RAM 用户 %s 未绑定 AliyunRAMFullAccess 或 AdministratorAccess 策略，无法自动创建最小权限子账号。", callerUser), nil
	}
	return arn, false, fmt.Sprintf("当前阿里云身份类型（%s）不支持自动创建 RAM 子账号，请使用主账号或管理员凭据，或执行下方手动命令。", idResp.IdentityType), nil
}

func newAliyunClientForRequest(req AliyunProvisionRequest, ak, sk string) *aliyunRPCClient {
	ramBase := strings.TrimSpace(req.RAMBaseURL)
	if ramBase == "" {
		ramBase = DefaultAliyunRAMBaseURL
	}
	stsBase := strings.TrimSpace(req.STSBaseURL)
	if stsBase == "" {
		stsBase = DefaultAliyunSTSBaseURL
	}
	return &aliyunRPCClient{
		ramBaseURL: ramBase,
		stsBaseURL: stsBase,
		ak:         ak,
		sk:         sk,
		httpClient: req.HTTPClient,
	}
}

func (req AliyunProvisionRequest) restoreEnabled(mode string) bool {
	return mode == AliyunModeBackupFull && (req.AllowRestore == nil || *req.AllowRestore)
}

// A new key inherits existing user grants. Never silently stack policies or
// detach a previous device's permissions when a label is reused.
func (client *aliyunRPCClient) checkUserPolicies(ctx context.Context, userName, policyName string) error {
	var attached ramListPoliciesForUserResp
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "ListPoliciesForUser", map[string]string{"UserName": userName}, &attached); err != nil {
		return fmt.Errorf("check existing RAM user permissions: %w", err)
	}
	for _, p := range attached.Policies.Policy {
		if p.PolicyType != "Custom" || p.PolicyName != policyName {
			return fmt.Errorf("RAM 用户 %s 已绑定其他策略 %s，请更换设备标识以创建独立账号", userName, p.PolicyName)
		}
	}
	return nil
}

// PreviewAliyunOSSProvision inspects caller permissions and existing RAM resources strictly read-only,
// returning the exact least-privilege policy JSON and manual CLI fallback commands when auto-provisioning is unavailable.
func PreviewAliyunOSSProvision(ctx context.Context, req AliyunProvisionRequest) (AliyunProvisionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bucket := strings.TrimSpace(req.Bucket)
	ak, sk, profileRegion, profileName, hasCreds, credErr := resolveAliyunAdminCredentials(req)

	endpoint, region, prefix, mode, err := normalizeProvisionTarget(req, profileRegion)
	if err != nil {
		return AliyunProvisionResult{}, err
	}
	allowRestore := req.restoreEnabled(mode)
	policyDoc, err := BuildAliyunOSSPolicyDocument(bucket, mode, allowRestore)
	if err != nil {
		return AliyunProvisionResult{}, err
	}
	userName, policyName := BuildAliyunRAMNames(bucket, mode, req.DeviceLabel, allowRestore)

	res := AliyunProvisionResult{
		Applied:            false,
		CanAutoProvision:   false,
		CallerProfile:      profileName,
		Bucket:             bucket,
		Endpoint:           endpoint,
		Region:             region,
		Prefix:             prefix,
		Mode:               mode,
		AllowRestore:       allowRestore,
		DeviceLabel:        strings.TrimSpace(req.DeviceLabel),
		RAMUserName:        userName,
		PolicyName:         policyName,
		PolicyDocumentJSON: policyDoc,
	}

	if credErr != nil {
		res.PermissionReason = fmt.Sprintf("未能加载阿里云管理员凭据：%v", credErr)
		res.ManualCLICommands = buildManualAliyunCLICommands(userName, policyName, policyDoc)
		return res, nil
	}
	if !hasCreds {
		res.PermissionReason = "未检测到本地 ~/.aliyun/config.json 管理员配置，且未提供管理员 AccessKey；可提供管理员凭据或在管理员终端执行下方命令。"
		res.ManualCLICommands = buildManualAliyunCLICommands(userName, policyName, policyDoc)
		return res, nil
	}

	client := newAliyunClientForRequest(req, ak, sk)
	arn, canAuto, permReason, idErr := checkAliyunCallerPermission(ctx, client)
	res.CallerIdentityARN = arn
	res.CanAutoProvision = canAuto
	res.PermissionReason = permReason
	if idErr != nil || !canAuto {
		res.ManualCLICommands = buildManualAliyunCLICommands(userName, policyName, policyDoc)
		return res, nil
	}

	// Read-only probes for existing user and custom policy.
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "GetUser", map[string]string{
		"UserName": userName,
	}, nil); err == nil {
		res.UserExisted = true
		if err := client.checkUserPolicies(ctx, userName, policyName); err != nil {
			return res, err
		}
	} else if !isAliyunErrorCode(err, "EntityNotExist.User") {
		res.Warnings = append(res.Warnings, fmt.Sprintf("检查 RAM 用户状态时出现警告：%v", err))
	}

	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "GetPolicy", map[string]string{
		"PolicyName": policyName,
		"PolicyType": "Custom",
	}, nil); err == nil {
		res.PolicyExisted = true
	} else if !isAliyunErrorCode(err, "EntityNotExist.Policy") {
		res.Warnings = append(res.Warnings, fmt.Sprintf("检查 RAM 策略状态时出现警告：%v", err))
	}

	return res, nil
}

// ApplyAliyunOSSProvision creates (or updates) a least-privilege Aliyun RAM sub-account and custom
// no-delete OSS policy, mints an AccessKey, stores it securely in the OS vault and/or exports an
// AES-256-GCM passphrase-encrypted credential bundle for another family device.
func ApplyAliyunOSSProvision(ctx context.Context, db *ledger.DB, vault *S3SecretStore, req AliyunProvisionRequest) (AliyunProvisionResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !req.Confirm {
		return AliyunProvisionResult{}, errors.New("confirm=true is required to apply Aliyun RAM provisioning")
	}

	exportPath := strings.TrimSpace(req.ExportBundlePath)
	if exportPath != "" && len(strings.TrimSpace(req.BundlePassphrase)) < minBundlePassphraseLen {
		return AliyunProvisionResult{}, fmt.Errorf("bundle_passphrase must be at least %d characters when export_bundle_path is set", minBundlePassphraseLen)
	}

	ak, sk, profileRegion, profileName, hasCreds, credErr := resolveAliyunAdminCredentials(req)
	if credErr != nil {
		return AliyunProvisionResult{}, credErr
	}
	if !hasCreds {
		return AliyunProvisionResult{}, errors.New("no Aliyun admin credentials available (configure ~/.aliyun/config.json or supply admin_access_key_id/admin_secret_access_key)")
	}

	bucket := strings.TrimSpace(req.Bucket)
	endpoint, region, prefix, mode, err := normalizeProvisionTarget(req, profileRegion)
	if err != nil {
		return AliyunProvisionResult{}, err
	}
	allowRestore := req.restoreEnabled(mode)
	policyDoc, err := BuildAliyunOSSPolicyDocument(bucket, mode, allowRestore)
	if err != nil {
		return AliyunProvisionResult{}, err
	}
	userName, policyName := BuildAliyunRAMNames(bucket, mode, req.DeviceLabel, allowRestore)

	client := newAliyunClientForRequest(req, ak, sk)
	arn, canAuto, permReason, idErr := checkAliyunCallerPermission(ctx, client)
	if idErr != nil {
		return AliyunProvisionResult{}, idErr
	}
	if !canAuto {
		return AliyunProvisionResult{}, errors.New(permReason)
	}

	res := AliyunProvisionResult{
		Applied:            false,
		CanAutoProvision:   true,
		CallerIdentityARN:  arn,
		CallerProfile:      profileName,
		Bucket:             bucket,
		Endpoint:           endpoint,
		Region:             region,
		Prefix:             prefix,
		Mode:               mode,
		AllowRestore:       allowRestore,
		DeviceLabel:        strings.TrimSpace(req.DeviceLabel),
		RAMUserName:        userName,
		PolicyName:         policyName,
		PolicyDocumentJSON: policyDoc,
	}

	// 1. Ensure RAM user exists.
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "GetUser", map[string]string{
		"UserName": userName,
	}, nil); err == nil {
		res.UserExisted = true
	} else if isAliyunErrorCode(err, "EntityNotExist.User") {
		displayName := "RollMori OSS " + bucket
		if len(displayName) > 64 {
			displayName = displayName[:64]
		}
		if cErr := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "CreateUser", map[string]string{
			"UserName":    userName,
			"DisplayName": displayName,
			"Comments":    "Managed by RollMori least-privilege OSS provisioner",
		}, nil); cErr != nil {
			return res, fmt.Errorf("create RAM user: %w", cErr)
		}
	} else {
		return res, fmt.Errorf("check RAM user: %w", err)
	}

	if res.UserExisted {
		if err := client.checkUserPolicies(ctx, userName, policyName); err != nil {
			return res, err
		}
	}

	// 2. Ensure custom policy exists and has latest least-privilege document as default version.
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "GetPolicy", map[string]string{
		"PolicyName": policyName,
		"PolicyType": "Custom",
	}, nil); err == nil {
		res.PolicyExisted = true
		if err := ensurePolicyVersionRoom(ctx, client, policyName); err != nil {
			return res, err
		}
		if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "CreatePolicyVersion", map[string]string{
			"PolicyName":     policyName,
			"PolicyDocument": policyDoc,
			"SetAsDefault":   "true",
		}, nil); err != nil {
			return res, fmt.Errorf("update RAM policy version: %w", err)
		}
	} else if isAliyunErrorCode(err, "EntityNotExist.Policy") {
		if cErr := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "CreatePolicy", map[string]string{
			"PolicyName":     policyName,
			"PolicyDocument": policyDoc,
			"Description":    fmt.Sprintf("RollMori least-privilege OSS policy (%s, no delete) for %s", mode, bucket),
		}, nil); cErr != nil {
			return res, fmt.Errorf("create RAM policy: %w", cErr)
		}
	} else {
		return res, fmt.Errorf("check RAM policy: %w", err)
	}

	// 3. Attach policy to RAM user (idempotent if already attached).
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "AttachPolicyToUser", map[string]string{
		"PolicyType": "Custom",
		"PolicyName": policyName,
		"UserName":   userName,
	}, nil); err != nil && !isAliyunErrorCode(err, "EntityAlreadyExists.User.Policy") {
		return res, fmt.Errorf("attach RAM policy to user: %w", err)
	}

	// 4. Mint a fresh AccessKey for the least-privilege RAM user.
	var keyResp ramCreateAccessKeyResp
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "CreateAccessKey", map[string]string{
		"UserName": userName,
	}, &keyResp); err != nil {
		if isAliyunErrorCode(err, "LimitExceeded.User.AccessKey") {
			return res, fmt.Errorf("RAM user %s already has the maximum number of AccessKeys (2); specify a distinct device_label to create a dedicated sub-account or revoke an unused key in Aliyun RAM console", userName)
		}
		return res, fmt.Errorf("create RAM AccessKey: %w", err)
	}
	newAK := strings.TrimSpace(keyResp.AccessKey.AccessKeyID)
	newSK := strings.TrimSpace(keyResp.AccessKey.AccessKeySecret)
	if newAK == "" || newSK == "" {
		return res, errors.New("Aliyun RAM returned empty AccessKey credentials")
	}

	cred := S3StoredCredential{
		Endpoint:        endpoint,
		Region:          region,
		Bucket:          bucket,
		Prefix:          prefix,
		PathStyle:       req.PathStyle,
		AccessKeyID:     newAK,
		SecretAccessKey: newSK,
		PermissionMode:  mode,
		RAMUserName:     userName,
		DeviceLabel:     strings.TrimSpace(req.DeviceLabel),
		SavedAt:         time.Now().UTC(),
	}

	// 5. Save to local OS vault if requested (default true when export_bundle_path == "").
	saveToLocal := exportPath == ""
	if req.SaveToLocalVault != nil {
		saveToLocal = *req.SaveToLocalVault
	}
	if saveToLocal {
		if vault == nil {
			vault = &S3SecretStore{}
		}
		backend, err := vault.Save(cred)
		if err != nil {
			return res, fmt.Errorf("save provisioned credentials to vault: %w", err)
		}
		res.SavedToVault = true
		res.VaultBackend = backend

		if db != nil {
			if err := updateArchiveCloudRoutingPreserveTargetKind(db, cred); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("凭据已保存到安全保险库，但同步归档云配置时出现警告：%v", err))
			}
		}
	}

	// 6. Export passphrase-encrypted multi-device bundle if requested.
	if exportPath != "" {
		bundleBytes, err := EncryptS3CredentialBundle(cred, req.BundlePassphrase)
		if err != nil {
			return res, fmt.Errorf("encrypt credential bundle: %w", err)
		}
		if err := writeS3SecretFile(exportPath, bundleBytes); err != nil {
			return res, fmt.Errorf("write credential bundle: %w", err)
		}
		res.ExportedBundlePath = exportPath
	}

	res.Applied = true
	res.AccessKeyHint = MaskAccessKeyID(newAK)
	return res, nil
}

func ensurePolicyVersionRoom(ctx context.Context, client *aliyunRPCClient, policyName string) error {
	var verResp ramListPolicyVersionsResp
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "ListPolicyVersions", map[string]string{
		"PolicyName": policyName,
		"PolicyType": "Custom",
	}, &verResp); err != nil {
		return fmt.Errorf("list RAM policy versions: %w", err)
	}
	versions := verResp.PolicyVersions.PolicyVersion
	if len(versions) < 5 {
		return nil
	}
	// Delete the oldest non-default version so CreatePolicyVersion succeeds.
	oldestIdx := -1
	for i, v := range versions {
		if v.IsDefaultVersion {
			continue
		}
		if oldestIdx == -1 || v.CreateDate < versions[oldestIdx].CreateDate {
			oldestIdx = i
		}
	}
	if oldestIdx == -1 {
		return errors.New("RAM policy has 5 versions and no non-default version available to rotate")
	}
	if err := client.call(ctx, client.ramBaseURL, aliyunRAMAPIVersion, "DeletePolicyVersion", map[string]string{
		"PolicyName": policyName,
		"VersionId":  versions[oldestIdx].VersionID,
	}, nil); err != nil {
		return fmt.Errorf("delete oldest RAM policy version %s: %w", versions[oldestIdx].VersionID, err)
	}
	return nil
}

// updateArchiveCloudRoutingPreserveTargetKind persists non-secret cloud routing metadata
// into archive_configs.cloud while strictly preserving the user's existing TargetKind.
func updateArchiveCloudRoutingPreserveTargetKind(db *ledger.DB, cred S3StoredCredential) error {
	cur, err := db.GetArchiveConfig()
	if err != nil {
		return err
	}
	loc, err := ArchiveS3Location(CloudSyncConfig{
		Endpoint:  cred.Endpoint,
		Region:    cred.Region,
		Bucket:    cred.Bucket,
		Prefix:    cred.Prefix,
		PathStyle: cred.PathStyle,
	})
	if err != nil {
		return err
	}
	cloud := &domain.ArchiveCloud{
		Endpoint:  cred.Endpoint,
		Region:    cred.Region,
		Bucket:    cred.Bucket,
		Prefix:    cred.Prefix,
		PathStyle: cred.PathStyle,
	}
	if cur.Cloud != nil && cur.Cloud.Endpoint == cred.Endpoint && cur.Cloud.Bucket == cred.Bucket {
		cloud.DefaultStorageClass = cur.Cloud.DefaultStorageClass
		cloud.RequireLocalPreview = cur.Cloud.RequireLocalPreview
		cloud.UploadStandardThumbnail = cur.Cloud.UploadStandardThumbnail
		cloud.LifecycleRules = cur.Cloud.LifecycleRules
	}
	cur.Cloud = cloud
	cur.CloudLocation = loc
	_, err = db.SaveArchiveConfig(cur)
	return err
}
