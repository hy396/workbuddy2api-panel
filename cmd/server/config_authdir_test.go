package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("WB2A_NO_AUTH_MIGRATION", "1")
	os.Exit(m.Run())
}

func isolateUserDirs(t *testing.T, root string) {
	t.Helper()
	t.Setenv("APPDATA", filepath.Join(root, "appdata"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	t.Setenv("HOME", root)
	t.Setenv("WB2A_AUTH_DIR", "")
	t.Setenv("WB2A_NO_AUTH_MIGRATION", "")
	t.Chdir(root)
}

// setAuthDirGOOS 伪装平台：桌面布局只在 Windows 生效，用例要在 Linux CI 上验那一支。
func setAuthDirGOOS(t *testing.T, goos string) {
	t.Helper()
	prev := authDirDesktopGOOS
	authDirDesktopGOOS = goos
	t.Cleanup(func() { authDirDesktopGOOS = prev })
}

func writeConfigFile(t *testing.T, path, authDir string) {
	t.Helper()
	content := `{}`
	if authDir != "" {
		content = `{"auth_dir":"` + filepath.ToSlash(authDir) + `"}`
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestLoadMigratesUserAuthsToProject：Windows 旧版默认目录（%APPDATA%\workbuddy2api、
// %APPDATA%\auths、%APPDATA%\workbuddy2api\auths）里的账号，启动时一次性迁回项目内 ./auths；
// 配置里写死旧 %APPDATA% 路径的也切回 ./auths。
func TestLoadMigratesUserAuthsToProject(t *testing.T) {
	setAuthDirGOOS(t, "windows")
	cases := []struct {
		name       string
		file       string
		oldDir     func() string
		cfgAuthDir func() string // 配置里写的 auth_dir；空 = 不写（用默认）
	}{
		{"appdata default dir, config 缺省", "workbuddy-appdata.json", workbuddyConfigDir, func() string { return "" }},
		{"appdata default dir, config 写死旧路径", "workbuddy-pinned.json", workbuddyConfigDir, workbuddyConfigDir},
		{"legacy %APPDATA%\\auths", "workbuddy-prev.json", legacyUserAuthDir, legacyUserAuthDir},
		{"legacy nested dir", "workbuddy-nested.json", legacyNestedAuthDir, legacyNestedAuthDir},
		{"config 写 ./auths", "workbuddy-progdir.json", workbuddyConfigDir, func() string { return "./auths" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			isolateUserDirs(t, root)

			old := tc.oldDir()
			if old == "" {
				t.Skip("no user config dir on this platform")
			}
			if err := os.MkdirAll(old, 0o700); err != nil {
				t.Fatal(err)
			}
			oldFile := filepath.Join(old, tc.file)
			if err := os.WriteFile(oldFile, []byte(`{"uid":"test"}`), 0o600); err != nil {
				t.Fatal(err)
			}

			cfgPath := filepath.Join(root, "config.json")
			writeConfigFile(t, cfgPath, tc.cfgAuthDir())
			c, err := Load(cfgPath)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}

			if c.AuthDir != legacyDefaultAuthDir {
				t.Fatalf("auth_dir=%q want %q", c.AuthDir, legacyDefaultAuthDir)
			}
			if _, err := os.Stat(filepath.Join(legacyDefaultAuthDir, tc.file)); err != nil {
				t.Fatalf("账号文件未迁回项目目录 ./auths: %v", err)
			}
			if _, err := os.Stat(oldFile); err != nil {
				t.Fatalf("旧目录原件应保留: %v", err)
			}
			if _, err := os.Stat(filepath.Join(legacyDefaultAuthDir, projectMigrationMarker)); err != nil {
				t.Fatalf("缺少迁移完成标记: %v", err)
			}
		})
	}
}

// 旧标记 .legacy-auths-migrated 已在 ./auths 里时，不能挡住新的反向迁移。
func TestOldMarkerDoesNotBlockProjectMigration(t *testing.T) {
	setAuthDirGOOS(t, "windows")
	root := t.TempDir()
	isolateUserDirs(t, root)

	if err := os.MkdirAll(legacyDefaultAuthDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDefaultAuthDir, ".legacy-auths-migrated"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldDir := workbuddyConfigDir()
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "workbuddy-oldmarker.json"), []byte(`{"uid":"test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "config.json")
	writeConfigFile(t, cfgPath, "./auths")
	c, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.AuthDir != legacyDefaultAuthDir {
		t.Fatalf("auth_dir=%q want ./auths", c.AuthDir)
	}
	if _, err := os.Stat(filepath.Join(legacyDefaultAuthDir, "workbuddy-oldmarker.json")); err != nil {
		t.Fatalf("旧标记不应挡住迁移: %v", err)
	}
}

// TestLoadKeepsAuthDirWhenMigrationFails：目标 ./auths 不可写时保持原 AuthDir，
// 不能把号池切空。
func TestLoadKeepsAuthDirWhenMigrationFails(t *testing.T) {
	setAuthDirGOOS(t, "windows")
	root := t.TempDir()
	isolateUserDirs(t, root)

	oldDir := workbuddyConfigDir()
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "workbuddy-test.json"), []byte(`{"uid":"test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 把 ./auths 建成同名文件，让目标目录不可用
	if err := os.WriteFile("auths", []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "config.json")
	writeConfigFile(t, cfgPath, oldDir)

	c, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if filepath.Clean(c.AuthDir) != filepath.Clean(oldDir) {
		t.Fatalf("迁移失败时应保持旧 auth_dir=%q，实际 %q", oldDir, c.AuthDir)
	}
}

func TestExplicitAuthDirIsNotOverridden(t *testing.T) {
	setAuthDirGOOS(t, "windows")
	t.Setenv("WB2A_AUTH_DIR", "")
	dir := t.TempDir()
	custom := filepath.Join(dir, "custom-auths")
	cfgPath := filepath.Join(dir, "config.json")
	writeConfigFile(t, cfgPath, custom)

	c, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if filepath.ToSlash(c.AuthDir) != filepath.ToSlash(custom) {
		t.Fatalf("auth_dir=%q want %q", c.AuthDir, custom)
	}
}

// TestAuthDirStaysProgramDirOffWindows：非 Windows 一直就是 ./auths，不往用户配置目录复制。
func TestAuthDirStaysProgramDirOffWindows(t *testing.T) {
	root := t.TempDir()
	isolateUserDirs(t, root)
	setAuthDirGOOS(t, "linux")

	if got := defaultAuthDir(); got != legacyDefaultAuthDir {
		t.Fatalf("defaultAuthDir()=%q want %q", got, legacyDefaultAuthDir)
	}
	if err := os.MkdirAll("auths", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("auths", "workbuddy-keep.json"), []byte(`{"uid":"keep"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "config.json")
	writeConfigFile(t, cfgPath, "./auths")

	c, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.AuthDir != legacyDefaultAuthDir {
		t.Fatalf("auth_dir=%q want %q", c.AuthDir, legacyDefaultAuthDir)
	}
	if _, err := os.Stat(filepath.Join("auths", "workbuddy-keep.json")); err != nil {
		t.Fatalf("程序目录里的账号不该被搬走: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workbuddyConfigDir(), "workbuddy-keep.json")); err == nil {
		t.Fatal("非 Windows 不该往用户配置目录复制凭证")
	}
}

// TestLegacyMigrationDoesNotResurrectRemovedAccount：迁移只跑一次（issue #336 同类问题）。
//
// 旧目录原件按设计保留，如果每次启动都「目标不存在就拷」，面板里删掉的号会被旧目录
// 里那份重新拷回来。迁移成功后落标记，之后一律跳过。
func TestLegacyMigrationDoesNotResurrectRemovedAccount(t *testing.T) {
	setAuthDirGOOS(t, "windows")
	root := t.TempDir()
	isolateUserDirs(t, root)

	oldDir := workbuddyConfigDir()
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(oldDir, "workbuddy-336.json")
	if err := os.WriteFile(oldFile, []byte(`{"uid":"test"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "config.json")
	writeConfigFile(t, cfgPath, "")

	if _, err := Load(cfgPath); err != nil {
		t.Fatalf("首次 Load: %v", err)
	}
	migrated := filepath.Join(legacyDefaultAuthDir, "workbuddy-336.json")
	if _, err := os.Stat(migrated); err != nil {
		t.Fatalf("首次启动应把 %%APPDATA%% 里的旧账号迁回 ./auths: %v", err)
	}
	// 面板「移除账号」= 删掉项目目录里的凭证文件
	if err := os.Remove(migrated); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(cfgPath); err != nil {
		t.Fatalf("第二次 Load: %v", err)
	}
	if _, err := os.Stat(migrated); err == nil {
		t.Fatal("第二次启动把删掉的账号从旧目录拷回来了（迁移标记没生效）")
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatalf("旧目录原件仍应保留: %v", err)
	}
}
