package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func zipRead(archive *zip.ReadCloser, name string) ([]byte, error) {
	for _, file := range archive.File {
		if file.Name != name {
			continue
		}
		if file.UncompressedSize64 > 8<<20 {
			return nil, fmt.Errorf("metadata file exceeds 8 MiB: %s", name)
		}
		stream, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		return io.ReadAll(io.LimitReader(stream, (8<<20)+1))
	}
	return nil, fmt.Errorf("missing archive member: %s", name)
}

func destinationFor(book, output string, inPlace bool) (string, error) {
	if inPlace {
		if output != "" {
			return "", fmt.Errorf("--output and --in-place cannot be combined")
		}
		return book, nil
	}
	if output == "" {
		output = strings.TrimSuffix(book, filepath.Ext(book)) + ".dango" + filepath.Ext(book)
	}
	inputAbs, _ := filepath.Abs(book)
	outputAbs, _ := filepath.Abs(output)
	same := inputAbs == outputAbs
	if info, err := os.Stat(output); err == nil {
		if original, err := os.Stat(book); err == nil {
			same = same || os.SameFile(info, original)
		}
	}
	if same {
		return "", fmt.Errorf("use --in-place to update the original with a .bak backup")
	}
	return output, nil
}

func rewriteArchive(book, output string, changes map[string][]byte, epub, inPlace, force bool) (retErr error) {
	if _, err := os.Stat(output); err == nil && !inPlace && !force {
		return fmt.Errorf("output already exists: %s (use --force)", output)
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	backupCreated := false
	renamed := false
	defer func() {
		if retErr != nil && backupCreated && !renamed {
			_ = os.Remove(book + ".bak")
		}
	}()
	if inPlace {
		original, err := os.Open(book)
		if err != nil {
			return err
		}
		backup, err := os.OpenFile(book+".bak", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			original.Close()
			return fmt.Errorf("create backup: %w", err)
		}
		backupCreated = true
		_, copyErr := io.Copy(backup, original)
		original.Close()
		closeErr := backup.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	before, err := zip.OpenReader(book)
	if err != nil {
		return err
	}
	defer before.Close()
	temp, err := os.CreateTemp(filepath.Dir(output), ".kodango-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	after := zip.NewWriter(temp)
	_ = after.SetComment(before.Comment)
	written := map[string]bool{}
	if epub {
		stream, err := after.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err = stream.Write([]byte("application/epub+zip")); err != nil {
			return err
		}
	}
	for _, file := range before.File {
		if epub && file.Name == "mimetype" {
			continue
		}
		data, replace := changes[file.Name]
		if !replace {
			if err := after.Copy(file); err != nil {
				return err
			}
			continue
		}
		if written[file.Name] {
			continue
		}
		header := file.FileHeader
		stream, err := after.CreateHeader(&header)
		if err != nil {
			return err
		}
		if _, err := stream.Write(data); err != nil {
			return err
		}
		written[file.Name] = true
	}
	for name, data := range changes {
		if written[name] {
			continue
		}
		stream, err := after.Create(name)
		if err != nil {
			return err
		}
		if _, err := stream.Write(data); err != nil {
			return err
		}
	}
	if err := after.Close(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := before.Close(); err != nil {
		return err
	}
	if err := os.Rename(temp.Name(), output); err != nil {
		return err
	}
	renamed = true
	return nil
}
