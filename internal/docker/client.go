package docker

import (
	"archive/tar"
	"context"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/docker/docker/api/types/build"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
)

func BuildImage(dockerClient *client.Client, ctx context.Context, buildContext io.Reader, imageName string) error {
	resp, err := dockerClient.ImageBuild(
		ctx,
		buildContext,
		build.ImageBuildOptions{
			Tags:       []string{imageName},
			Dockerfile: "Dockerfile",
			Remove:     true,
		},
	)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(os.Stdout, resp.Body)
	return nil
}

func RunContainer(dockerClient *client.Client, ctx context.Context, imageName string) (string, error) {
	resp, err := dockerClient.ContainerCreate(
		ctx,
		&container.Config{
			Image: "alpino:latest", // Keeping the original image name from main.go
		},
		&container.HostConfig{
			AutoRemove: true,
		},
		nil,
		nil,
		"",
	)
	if err != nil {
		log.Println(err)
		return "", err
	}

	containerID := resp.ID

	// Start container
	if err := dockerClient.ContainerStart(ctx, containerID, container.StartOptions{}); err != nil {
		log.Println(err)
		return "", err
	}

	return containerID, nil
}

func TarDirectory(dir string) (io.ReadCloser, error) {
	pr, pw := io.Pipe()
	tw := tar.NewWriter(pw)

	go func() {
		defer pw.Close()
		defer tw.Close()

		filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}

			// Skip .git and Docker artifacts
			if info.IsDir() && info.Name() == ".git" {
				return filepath.SkipDir
			}

			header, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}

			// Make paths relative
			relPath, _ := filepath.Rel(dir, path)
			header.Name = relPath

			if err := tw.WriteHeader(header); err != nil {
				return err
			}

			if info.Mode().IsRegular() {
				f, err := os.Open(path)
				if err != nil {
					return err
				}
				defer f.Close()

				io.Copy(tw, f)
			}

			return nil
		})
	}()

	return pr, nil
}
