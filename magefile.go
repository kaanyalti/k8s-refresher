//go:build mage
// +build mage

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"
)

const (
	pgadminRepoUrl     = "https://helm.runix.net"
	pgAdminRepo        = "runix"
	chartmuseumRepoUrl = "https://chartmuseum.github.io/charts"
	chartmuseumRepo    = "chartmuseum"
	traefikRepoUrl     = "https://traefik.github.io/charts"
	traefikRepo        = "traefik"
	bitnamiRepoUrl     = "https://charts.bitnami.com/bitnami"
	bitnamiRepo        = "bitnami"
)

func addHelmRepo(repoUrl string, repo string) error {
	cmd := exec.Command("helm", "repo", "add", repo, repoUrl)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

type helmRepository struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type helmRepoOutput struct {
	Repositories []helmRepository `json:"repositories"`
}

func helmRepoExists(repoUrl string, repo string) bool {
	cmd := exec.Command("helm", "repo", "list", "--output", "json")
	res, err := cmd.Output()
	if err != nil {
		return false
	}
	var output helmRepoOutput
	err = json.Unmarshal(res, &output)
	if err != nil {
		return false
	}
	return slices.Contains(output.Repositories, helmRepository{Name: repo, URL: repoUrl})
}

// BuildContainerImage builds images using docker compose (covers all services)
func BuildContainerImage() error {
	fmt.Println("Building images with docker compose...")
	cmd := exec.Command("docker", "compose", "build")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// Push pushes images using docker compose (covers all services)
func Push() error {
	fmt.Println("Pushing images with docker compose...")
	cmd := exec.Command("docker", "compose", "push")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// Build builds the container image and pushes it to the repository
func Build() error {
	fmt.Println("Building and pushing Docker images via docker compose...")
	if err := BuildContainerImage(); err != nil {
		return fmt.Errorf("failed to build images: %w", err)
	}
	if err := Push(); err != nil {
		return fmt.Errorf("failed to push images: %w", err)
	}
	fmt.Println("Successfully built and pushed Docker images!")
	return nil
}

// CreateCluster creates a k3d cluster for local development
func CreateCluster() error {
	fmt.Println("Creating k3d cluster...")

	cmd := exec.Command("k3d", "cluster", "create", "k8s-refresher",
		"--port", "80:80@loadbalancer",
		"--port", "443:443@loadbalancer",
		"--port", "8000:8000@loadbalancer",
		"--k3s-arg", "--disable=traefik@server:0",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

// DeleteCluster deletes the k3d cluster
func DeleteCluster() error {
	fmt.Println("Deleting k3d cluster...")

	cmd := exec.Command("k3d", "cluster", "delete", "k8s-refresher")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func GenerateCert() error {
	fmt.Println("Generating self-signed certificate...")
	cmd := exec.Command("openssl", "req", "-x509", "-nodes", "-days", "365", "-newkey", "rsa:2048",
		"-keyout", "tls.key", "-out", "tls.crt",
		"-subj", "/CN=*.docker.localhost")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func AddCert() error {
	fmt.Println("Adding certificate to Kubernetes...")
	cmd := exec.Command("kubectl", "create", "secret", "tls", "local-selfsigned-tls",
		"--cert=tls.crt", "--key=tls.key", "--namespace", "traefik")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func InstallTraefik() error {
	fmt.Println("Installing Traefik...")

	cmd := exec.Command("kubectl", "apply", "-f", "traefik/namespace.yaml")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to create namespace: %w", err)
	}

	if err := GenerateCert(); err != nil {
		return fmt.Errorf("failed to generate certificate: %w", err)
	}

	if err := AddCert(); err != nil {
		return fmt.Errorf("failed to add certificate: %w", err)
	}

	cmd = exec.Command("helm", "install", "traefik", "traefik/traefik",
		"--values", "traefik/values.yaml",
		"--namespace", "traefik",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func InstallChartMuseum() error {
	fmt.Println("Installing ChartMuseum...")
	cmd := exec.Command("kubectl", "apply", "-f", "./chartmuseum/namespace.yaml")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to create namespace: %w", err)
	}

	cmd = exec.Command("helm", "upgrade", "--install", "chartmuseum", "chartmuseum/chartmuseum",
		"--namespace", "chartmuseum",
		"-f", "./chartmuseum/values.yaml",
		"--wait",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to install/upgrade chartmuseum: %w", err)
	}

	// Apply HTTPRoute for ChartMuseum (Gateway API)
	cmd = exec.Command("kubectl", "apply", "-f", "./chartmuseum/httproute.yaml")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to create httproute: %w", err)
	}

	return nil
}

func AddChartMuseumRepository() error {
	fmt.Println("Adding ChartMuseum repository...")
	cmd := exec.Command("helm", "repo", "add", "chartmuseum", "https://charts.localhost", "--insecure-skip-tls-verify")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// PackageChart packages the Helm chart to dist/charts
func PackageChart() error {
	fmt.Println("Packaging Helm chart ...")
	if err := os.RemoveAll(filepath.Join("dist", "charts")); err != nil {
		return fmt.Errorf("failed to remove dist/charts: %w", err)
	}

	if err := os.MkdirAll(filepath.Join("dist", "charts"), 0o755); err != nil {
		return fmt.Errorf("failed to create dist/charts: %w", err)
	}

	// Update dependencies
	dep := exec.Command("helm", "dependency", "update", "helm")
	dep.Stdout = os.Stdout
	dep.Stderr = os.Stderr
	if err := dep.Run(); err != nil {
		return fmt.Errorf("failed to update helm dependencies: %w", err)
	}

	version := os.Getenv("CHART_VERSION")
	if version == "" {
		version = "0.1.0"
	}

	version = version + "-" + time.Now().UTC().Format("20060102-150405")

	appVersion := os.Getenv("APP_VERSION")
	if appVersion == "" {
		appVersion = version
	}

	pkg := exec.Command(
		"helm", "package", "helm",
		"-d", filepath.Join("dist", "charts"),
		"--version", version,
		"--app-version", appVersion,
	)
	pkg.Stdout = os.Stdout
	pkg.Stderr = os.Stderr
	return pkg.Run()
}

// PushChart pushes the packaged chart to ChartMuseum via its HTTP API
// CHART_REPO_URL env var can override the default https://charts.localhost
func PushChart() error {
	fmt.Println("Pushing Helm chart to ChartMuseum ...")
	repoURL := os.Getenv("CHART_REPO_URL")
	if repoURL == "" {
		repoURL = "https://charts.localhost"
	}

	matches, err := filepath.Glob(filepath.Join("dist", "charts", "*.tgz"))
	if err != nil {
		return fmt.Errorf("failed to find packaged charts: %w", err)
	}
	if len(matches) == 0 {
		return fmt.Errorf("no packaged charts found in dist/charts; run 'mage packagechart' first")
	}
	chartPath := matches[len(matches)-1]

	// Allow self-signed TLS during local development
	push := exec.Command("curl", "-sS", "--fail", "-L", "--insecure", "--data-binary", "@"+chartPath, repoURL+"/api/charts")
	push.Stdout = os.Stdout
	push.Stderr = os.Stderr
	return push.Run()
}

// InstallFromRepo installs the app chart from the 'mycharts' repo
func InstallFromRepo() error {
	fmt.Println("Installing k8s-refresher from repo 'mycharts' ...")

	// Ensure we have the latest index
	upd := exec.Command("helm", "repo", "update")
	upd.Stdout = os.Stdout
	upd.Stderr = os.Stderr
	if err := upd.Run(); err != nil {
		return fmt.Errorf("failed to update helm repos: %w", err)
	}

	// Install/upgrade into target namespace
	cmd := exec.Command("helm", "upgrade", "--install", "k8s-refresher", "mycharts/k8s-refresher",
		"--insecure-skip-tls-verify", "--devel", "--namespace", "k8s-refresher", "--create-namespace")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func InstallPgAdmin() error {
	fmt.Println("Installing pgAdmin...")
	if !helmRepoExists(pgadminRepoUrl, pgAdminRepo) {
		fmt.Println("Adding pgAdmin repository...")
		if err := addHelmRepo(pgadminRepoUrl, pgAdminRepo); err != nil {
			return fmt.Errorf("failed to add pgadmin repository: %w", err)
		}
	}
	cmd := exec.Command("helm", "upgrade", "--install", "pgadmin", pgAdminRepo+"/pgadmin",
		"--namespace", "pgadmin",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func InstallPg() error {
	fmt.Println("Installing pg...")
	if !helmRepoExists(bitnamiRepoUrl, bitnamiRepo) {
		fmt.Println("Adding bitnami repository...")
		if err := addHelmRepo(bitnamiRepoUrl, bitnamiRepo); err != nil {
			return fmt.Errorf("failed to add bitnami repository: %w", err)
		}
	}
	cmd := exec.Command("helm", "upgrade", "--install", "pg", bitnamiRepo+"/postgresql",
		"--namespace", "pg",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func PackageAndInstall() error {
	if err := PackageChart(); err != nil {
		return fmt.Errorf("failed to package chart: %w", err)
	}
	if err := PushChart(); err != nil {
		return fmt.Errorf("failed to push chart: %w", err)
	}
	if err := InstallFromRepo(); err != nil {
		return fmt.Errorf("failed to install chart: %w", err)
	}
	return nil
}

// ClearChartRepo deletes all charts from ChartMuseum and refreshes Helm repos
func ClearChartRepo() error {
	fmt.Println("Clearing ChartMuseum repository ...")
	repoURL := os.Getenv("CHART_REPO_URL")
	if repoURL == "" {
		repoURL = "https://charts.localhost"
	}

	// List charts
	listCmd := exec.Command("curl", "-sS", "-L", "--insecure", repoURL+"/api/charts")
	out, err := listCmd.Output()
	if err != nil {
		return fmt.Errorf("failed to list charts: %w", err)
	}

	var charts map[string]any
	if err := json.Unmarshal(out, &charts); err != nil {
		return fmt.Errorf("failed to parse charts list: %w", err)
	}

	// For each chart, list versions and delete each version explicitly
	for name := range charts {
		// GET /api/charts/<name> → array of versions with field "version"
		versCmd := exec.Command("curl", "-sS", "-L", "--insecure", repoURL+"/api/charts/"+name)
		versOut, err := versCmd.Output()
		if err != nil {
			return fmt.Errorf("failed to list versions for %s: %w", name, err)
		}

		var entries []map[string]any
		if err := json.Unmarshal(versOut, &entries); err != nil {
			return fmt.Errorf("failed to parse versions for %s: %w", name, err)
		}

		for _, e := range entries {
			vAny, ok := e["version"]
			if !ok {
				continue
			}
			ver, ok := vAny.(string)
			if !ok || ver == "" {
				continue
			}
			fmt.Printf("Deleting %s/%s ...\n", name, ver)
			del := exec.Command("curl", "-sS", "-L", "--insecure", "-X", "DELETE", repoURL+"/api/charts/"+name+"/"+ver)
			del.Stdout = os.Stdout
			del.Stderr = os.Stderr
			if err := del.Run(); err != nil {
				return fmt.Errorf("failed to delete %s/%s: %w", name, ver, err)
			}
		}
	}

	// Refresh local Helm cache
	upd := exec.Command("helm", "repo", "update")
	upd.Stdout = os.Stdout
	upd.Stderr = os.Stderr
	return upd.Run()
}

func LocalDev() error {
	if err := CreateCluster(); err != nil {
		return fmt.Errorf("failed to create cluster: %w", err)
	}
	if err := InstallTraefik(); err != nil {
		return fmt.Errorf("failed to install traefik: %w", err)
	}
	if err := InstallChartMuseum(); err != nil {
		return fmt.Errorf("failed to install chartmuseum: %w", err)
	}
	// if err := AddChartMuseumRepository(); err != nil {
	// 	return fmt.Errorf("failed to add chartmuseum repository: %w", err)
	// }
	if err := PackageAndInstall(); err != nil {
		return fmt.Errorf("failed to package and install chart: %w", err)
	}
	return nil
}
