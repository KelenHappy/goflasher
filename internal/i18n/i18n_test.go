package i18n

import (
	"strings"
	"testing"
)

func TestParseLocale(t *testing.T) {
	tests := map[string]Locale{"zh_TW.UTF-8": TraditionalChinese, "zh-CN": SimplifiedChinese, "zh-Hans": SimplifiedChinese, "ja_JP.UTF-8": Japanese, "jp": Japanese, "en_US.UTF-8": English, "C": English, "": English}
	for input, want := range tests {
		if got := ParseLocale(input); got != want {
			t.Errorf("ParseLocale(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCatalogsHaveSameMessages(t *testing.T) {
	for _, locale := range []Locale{TraditionalChinese, SimplifiedChinese, Japanese} {
		assertCatalogMatchesEnglish(t, locale)
	}
}

func assertCatalogMatchesEnglish(t *testing.T, locale Locale) {
	t.Helper()
	assertCatalogContainsIDs(t, locale, English)
	assertCatalogContainsIDs(t, English, locale)
}

func assertCatalogContainsIDs(t *testing.T, target, source Locale) {
	t.Helper()
	for id := range catalogs[source] {
		if _, ok := catalogs[target][id]; !ok {
			t.Errorf("%s catalog is missing %q (present in %s)", target, id, source)
		}
	}
}

func TestTranslateAndFallback(t *testing.T) {
	if got := New("zh-TW").T("log.devices", 2); got != "找到 2 個允許的 USB 裝置" {
		t.Fatalf("unexpected translation: %q", got)
	}
	if got := New("unsupported").T("status.ready"); got != "Ready" {
		t.Fatalf("unexpected fallback: %q", got)
	}
	if got := New("en").T("missing.message"); got != "missing.message" {
		t.Fatalf("unexpected missing-message result: %q", got)
	}
}

func TestImageChooserLabelsAreLocalized(t *testing.T) {
	tests := []struct {
		locale                 string
		title, accept, dismiss string
	}{
		{locale: "en", title: "Choose an image file", accept: "Choose", dismiss: "Cancel"},
		{locale: "zh-TW", title: "選擇映像檔案", accept: "選擇", dismiss: "取消"},
		{locale: "zh-CN", title: "选择镜像文件", accept: "选择", dismiss: "取消"},
		{locale: "ja", title: "イメージファイルを選択", accept: "選択", dismiss: "キャンセル"},
	}
	for _, tt := range tests {
		tr := New(tt.locale)
		if got := tr.T("picker.image.title"); got != tt.title {
			t.Errorf("%s title = %q, want %q", tt.locale, got, tt.title)
		}
		if got := tr.T("picker.image.accept"); got != tt.accept {
			t.Errorf("%s accept = %q, want %q", tt.locale, got, tt.accept)
		}
		if got := tr.T("action.cancel"); got != tt.dismiss {
			t.Errorf("%s dismiss = %q, want %q", tt.locale, got, tt.dismiss)
		}
	}
}

func TestWindowsPlanAndProgressNeverFallBackInEnglishOrTraditionalChinese(t *testing.T) {
	keys := []string{"plan.windows.summary", "plan.split.reason.none", "plan.split.reason.fat32", "stage.inspecting", "stage.planning", "stage.staging_wim", "stage.splitting_wim", "stage.formatting", "stage.extracting", "stage.verifying_filesystem"}
	for _, locale := range []Locale{English, TraditionalChinese} {
		for _, key := range keys {
			assertExplicitTranslation(t, locale, key)
		}
	}
	if catalogs[English]["plan.windows.summary"] == catalogs[TraditionalChinese]["plan.windows.summary"] {
		t.Fatal("Traditional Chinese plan summary unintentionally falls back to English")
	}
}

func assertExplicitTranslation(t *testing.T, locale Locale, key string) {
	t.Helper()
	message, ok := catalogs[locale][key]
	if !ok {
		t.Errorf("%s has no translation for %s", locale, key)
		return
	}
	if message == "" {
		t.Errorf("%s has an empty translation for %s", locale, key)
		return
	}
	if message == key {
		t.Errorf("%s translation for %s falls back to its key", locale, key)
	}
}

// TestSimplifiedChineseHasNoTraditionalCharacters looks for characters that
// exist only in Traditional Chinese text among the words this catalog uses.
func TestSimplifiedChineseHasNoTraditionalCharacters(t *testing.T) {
	const traditionalOnly = "檢規劃暫區擷檔驗證統寫進壓縮裝選擇開關閉語設備記錄儲載錯誤無標識執顯時間"
	for id, message := range catalogs[SimplifiedChinese] {
		for _, r := range message {
			if strings.ContainsRune(traditionalOnly, r) {
				t.Errorf("%s contains Traditional character %q: %s", id, r, message)
			}
		}
	}
}

func TestMessagesDoNotAlignWithSpaces(t *testing.T) {
	for locale, catalog := range catalogs {
		for id, message := range catalog {
			if strings.Contains(message, "  ") {
				t.Errorf("%s %s is padded with spaces: %q", locale, id, message)
			}
		}
	}
}
