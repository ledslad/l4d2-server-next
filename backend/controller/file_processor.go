package controller

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"l4d2-manager-next/consts"
	"l4d2-manager-next/logic"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/axgle/mahonia"
	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
)

var chineseDecoder = mahonia.NewDecoder("gbk")
var errUnsupportedMapFile = errors.New("不支持的文件类型，只支持vpk, zip, rar, 7z文件")

// checkMapExists 检查地图文件是否已存在
func checkMapExists(filename string) error {
	_, statErr := os.Stat(consts.MapListFilePath)
	if !os.IsNotExist(statErr) {
		maps, readErr := os.ReadFile(consts.MapListFilePath)
		if readErr != nil {
			return errors.New("获取地图记录文件失败")
		}
		for _, mapName := range strings.Split(string(maps), "\n") {
			if strings.TrimSpace(mapName) != "" && strings.EqualFold(sanitizeMapVPKFilename(mapName), filename) {
				return errors.New("地图 " + filename + " 已经存在")
			}
		}
	}
	return nil
}

// extractFile 从zip文件中解压单个文件
func extractFile(f *zip.File, destPath string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return err
	}

	outFile, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer outFile.Close()

	_, err = io.Copy(outFile, rc)
	return err
}

func createVPKProcessingTempFile(cleanName string) (string, func(), error) {
	tempRoot := filepath.Join(consts.AddonsBasePath, logic.VPKTrimTempDirName)
	if err := os.MkdirAll(tempRoot, 0755); err != nil {
		return "", nil, fmt.Errorf("创建VPK处理临时目录失败: %w", err)
	}

	tempDir, err := os.MkdirTemp(tempRoot, "incoming-")
	if err != nil {
		return "", nil, fmt.Errorf("创建VPK处理任务目录失败: %w", err)
	}

	cleanup := func() {
		os.RemoveAll(tempDir)
	}
	return filepath.Join(tempDir, cleanName), cleanup, nil
}

// sanitizeFilename preserves the source basename and only replaces characters
// that cannot safely be represented on supported filesystems.
func sanitizeFilename(filename string) string {
	filename = strings.TrimSpace(strings.ReplaceAll(filename, "\x00", ""))
	filename = strings.ReplaceAll(filename, "\\", "/")
	filename = filepath.Base(filename)

	ext := filepath.Ext(filename)
	nameWithoutExt := strings.TrimSuffix(filename, ext)
	ext = sanitizeFileExtension(ext)

	reg := regexp.MustCompile(`[\x00-\x1f<>:"/\\|?*]+`)
	cleanName := reg.ReplaceAllString(nameWithoutExt, "_")
	cleanName = strings.TrimRight(cleanName, " .")
	if cleanName == "" {
		cleanName = "downloaded_file"
	}
	if isWindowsReservedFilename(cleanName) {
		cleanName += "_"
	}
	cleanName = truncateFilenamePart(cleanName, 180)

	return cleanName + ext
}

// A dot in the VPK stem can prevent the Linux game from mounting it.
// Keep this separate from validation of existing files and archive names.
func sanitizeMapVPKFilename(filename string) string {
	filename = mapSourceBasename(filename)
	ext := filepath.Ext(filename)
	if strings.EqualFold(ext, ".vpk") {
		filename = strings.TrimSuffix(filename, ext)
	} else {
		ext = ".vpk"
	}
	stem := strings.Trim(filename, " .")
	return sanitizeFilename(strings.ReplaceAll(stem, ".", "-") + ext)
}

func mapSourceBasename(filename string) string {
	return filepath.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
}

func sanitizeFileExtension(ext string) string {
	if ext == "" {
		return ""
	}
	extName := strings.TrimPrefix(ext, ".")
	reg := regexp.MustCompile(`[^a-z0-9]+`)
	if !reg.MatchString(strings.ToLower(extName)) {
		return "." + truncateFilenamePart(extName, 16)
	}
	extName = reg.ReplaceAllString(strings.ToLower(extName), "")
	if extName == "" {
		return ""
	}
	return "." + truncateFilenamePart(extName, 16)
}

func truncateFilenamePart(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes])
}

func isWindowsReservedFilename(name string) bool {
	switch strings.ToUpper(name) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

// ProcessFile 处理文件（vpk或zip或rar或7z），统一的文件处理入口
func ProcessFile(filePath string) ([]string, error) {
	return processMapFile(filePath, filepath.Base(filePath), nil)
}

func processMapFile(filePath, filename string, meta *logic.WorkshopMeta) ([]string, error) {
	filename = mapSourceBasename(filename)
	batch := newMapImportBatch()
	batch.workshopMeta = meta
	defer batch.cleanup()
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".vpk":
		return batch.installVPK(filePath, filename)
	case ".zip":
		return batch.installZip(filePath)
	case ".rar":
		return batch.installRar(filePath)
	case ".7z":
		return batch.install7z(filePath)
	}
	signature, err := readMapFileSignature(filePath)
	if err != nil {
		return nil, err
	}
	if signature == vpkFileSignature {
		return batch.installVPK(filePath, filename)
	}
	return nil, errUnsupportedMapFile
}

const vpkFileSignature = "\x34\x12\xaa\x55"

func readMapFileSignature(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	var header [4]byte
	n, err := io.ReadFull(file, header[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	return string(header[:n]), nil
}

// decodeMapZIPName resolves an entry name before applying the usual VPK filename rules.
func decodeMapZIPName(f *zip.File) string {
	if f.Flags&(1<<11) != 0 && utf8.ValidString(f.Name) {
		return f.Name
	}
	// Info-ZIP Unicode Path (0x7075) stores a version byte, the CRC-32
	// of the raw name, then the UTF-8 path.
	for extra := f.Extra; len(extra) >= 4; {
		id := binary.LittleEndian.Uint16(extra)
		size := int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if size > len(extra) {
			break
		}
		field := extra[:size]
		extra = extra[size:]
		if id == 0x7075 && len(field) > 5 && field[0] == 1 &&
			binary.LittleEndian.Uint32(field[1:5]) == crc32.ChecksumIEEE([]byte(f.Name)) && utf8.Valid(field[5:]) {
			return string(field[5:])
		}
	}
	// Some ZIP writers store UTF-8 names and leave bit 11 unset.
	if utf8.ValidString(f.Name) {
		return f.Name
	}
	return chineseDecoder.ConvertString(f.Name)
}

func (batch *mapImportBatch) installZip(zipPath string) ([]string, error) {
	// 打开zip文件
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("打开zip文件失败: %v", err)
	}
	defer reader.Close()

	vpkReg := regexp.MustCompile(`(?i)\.vpk$`)

	// 解压vpk文件
	for _, f := range reader.File {
		name := decodeMapZIPName(f)
		if !f.FileInfo().IsDir() && vpkReg.MatchString(name) {
			tempPath, cleanup, err := createVPKProcessingTempFile("entry.vpk")
			if err != nil {
				return nil, err
			}

			if err := extractFile(f, tempPath); err != nil {
				cleanup()
				return nil, fmt.Errorf("解压文件失败: %v", err)
			}

			if err := batch.add(tempPath, name); err != nil {
				cleanup()
				return nil, err
			}
			cleanup()

		}
	}

	if len(batch.maps) == 0 {
		return nil, errors.New("zip文件中未找到vpk文件")
	}

	return batch.commit()
}

func (batch *mapImportBatch) installRar(rarPath string) ([]string, error) {
	// 打开rar文件
	file, err := os.Open(rarPath)
	if err != nil {
		return nil, fmt.Errorf("打开rar文件失败: %w", err)
	}
	defer file.Close()

	rr, err := rardecode.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("创建rar读取器失败: %w", err)
	}

	vpkReg := regexp.MustCompile(`(?i)\.vpk$`)

	for {
		header, err := rr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取rar内容失败: %w", err)
		}

		if header.IsDir {
			continue
		}

		if vpkReg.MatchString(header.Name) {
			tempPath, cleanup, err := createVPKProcessingTempFile("entry.vpk")
			if err != nil {
				return nil, err
			}

			if err := writeReaderToFile(rr, tempPath, 0666); err != nil {
				cleanup()
				return nil, fmt.Errorf("写入文件失败: %w", err)
			}

			if err := batch.add(tempPath, header.Name); err != nil {
				cleanup()
				return nil, err
			}
			cleanup()

		}
	}

	if len(batch.maps) == 0 {
		return nil, errors.New("rar文件中未找到vpk文件")
	}

	return batch.commit()
}

func (batch *mapImportBatch) install7z(sevenZipPath string) ([]string, error) {
	r, err := sevenzip.OpenReader(sevenZipPath)
	if err != nil {
		return nil, fmt.Errorf("打开7z文件失败: %v", err)
	}
	defer r.Close()

	vpkReg := regexp.MustCompile(`(?i)\.vpk$`)

	for _, f := range r.File {
		if !f.FileInfo().IsDir() && vpkReg.MatchString(f.Name) {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("打开7z内部文件失败: %v", err)
			}

			tempPath, cleanup, err := createVPKProcessingTempFile("entry.vpk")
			if err != nil {
				rc.Close()
				return nil, err
			}

			if err := writeReaderToFile(rc, tempPath, 0666); err != nil {
				cleanup()
				rc.Close()
				return nil, fmt.Errorf("写入文件失败: %v", err)
			}
			rc.Close()

			if err := batch.add(tempPath, f.Name); err != nil {
				cleanup()
				return nil, err
			}
			cleanup()

		}
	}

	if len(batch.maps) == 0 {
		return nil, errors.New("7z文件中未找到vpk文件")
	}

	return batch.commit()
}

func (batch *mapImportBatch) installVPK(vpkPath, filename string) ([]string, error) {
	if err := batch.add(vpkPath, filename); err != nil {
		return nil, err
	}
	return batch.commit()
}

func writeReaderToFile(reader io.Reader, dest string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}

	destFile, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer destFile.Close()

	_, err = io.Copy(destFile, reader)
	return err
}

func moveFile(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}

	if err := os.Rename(src, dest); err == nil {
		return nil
	}

	if err := copyFile(src, dest); err != nil {
		return err
	}
	return os.Remove(src)
}

// copyFile 复制文件的工具函数
func copyFile(src, dest string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	destFile, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer destFile.Close()

	_, err = io.Copy(destFile, sourceFile)
	return err
}
