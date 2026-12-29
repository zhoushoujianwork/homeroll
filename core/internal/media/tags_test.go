package media

import (
	"reflect"
	"testing"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

func TestInferRuleTags(t *testing.T) {
	tests := []struct {
		name      string
		file      string
		uri       string
		mediaType domain.MediaType
		category  domain.AssetCategory
		want      []string
	}{
		{
			name:      "chinese id card in folder",
			file:      "IMG_001.jpg",
			uri:       "/Photos/家人证件/身份证正面/IMG_001.jpg",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryUnclassified,
			want:      []string{"证件"},
		},
		{
			name:      "english passport",
			file:      "my_passport_scan.png",
			uri:       "/docs/my_passport_scan.png",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryUnclassified,
			want:      []string{"证件"},
		},
		{
			name:      "invoice and screenshot",
			file:      "Screenshot_20260401_电子发票.png",
			uri:       "/Desktop/Screenshot_20260401_电子发票.png",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryScreenshot,
			want:      []string{"截图", "票据账单"},
		},
		{
			name:      "exported wechat photo is not necessarily a chat screenshot",
			file:      "mmexport1712345678.jpg",
			uri:       "/WeChat/mmexport1712345678.jpg",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryUnclassified,
			want:      nil,
		},
		{
			name:      "chat screenshot with evidence",
			file:      "微信截图20260101.png",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryUnclassified,
			want:      []string{"截图", "聊天截图"},
		},
		{
			name:      "courier express",
			file:      "顺丰取件码.png",
			uri:       "/Downloads/顺丰取件码.png",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryUnclassified,
			want:      []string{"快递物流"},
		},
		{
			name:      "whiteboard diagram",
			file:      "system_architecture_diagram.png",
			uri:       "/Work/白板/system_architecture_diagram.png",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryUnclassified,
			want:      []string{"文档白板"},
		},
		{
			name:      "media type tags raw",
			file:      "DSC00123.ARW",
			uri:       "/SDCard/DSC00123.ARW",
			mediaType: domain.MediaRAW,
			category:  domain.CategoryFamily,
			want:      []string{"RAW 原片"},
		},
		{
			name:      "media type tags video and pano",
			file:      "VID_20260101.MP4",
			uri:       "/Videos/VID_20260101.MP4",
			mediaType: domain.MediaVideo,
			category:  domain.CategoryFamily,
			want:      []string{"视频"},
		},
		{
			name:      "panorama360",
			file:      "VID_360.insv",
			uri:       "/Insta360/VID_360.insv",
			mediaType: domain.MediaPanorama360,
			category:  domain.CategoryFamily,
			want:      []string{"全景"},
		},
		{
			name:      "plain family photo no rule tags",
			file:      "IMG_20260501_123456.HEIC",
			uri:       "/Pictures/2026/IMG_20260501_123456.HEIC",
			mediaType: domain.MediaPhoto,
			category:  domain.CategoryFamily,
			want:      nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := InferRuleTags(tc.file, tc.uri, tc.mediaType, tc.category)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("InferRuleTags(%q, %q, %q, %q) = %v, want %v", tc.file, tc.uri, tc.mediaType, tc.category, got, tc.want)
			}
		})
	}
}
