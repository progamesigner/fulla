package fulla

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

func client(ctx context.Context, c config, args []string) error {
	var body io.Reader
	if args[0] == "put" {
		sealed, err := readSealed(os.Stdin)
		if err != nil {
			return err
		}
		body = strings.NewReader(sealed)
	}
	httpClient := http.Client{CheckRedirect: noRedirect}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return errors.New("invalid CA bundle")
		}
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		httpClient.Transport = tr
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lofn", "token", c.URL)
	cmd.Stderr = os.Stderr
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("lofn token: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return errors.New("invalid Lofn token")
	}
	endpoint := c.URL + "/v1/items"
	if len(args) == 2 {
		endpoint += "/" + args[1]
	}
	request := func(method, tag string, body io.Reader) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if tag != "" {
			req.Header.Set("If-Match", tag)
		}
		return httpClient.Do(req)
	}
	method, tag := "GET", ""
	if args[0] == "put" || args[0] == "rm" {
		head, err := request("HEAD", "", nil)
		if err != nil {
			return err
		}
		head.Body.Close()
		tag = head.Header.Get("ETag")
		if head.StatusCode == 404 && args[0] == "put" {
			tag = `"0"`
		} else if head.StatusCode != 200 || tag == "" {
			return statusError(head)
		}
		method = "DELETE"
		if args[0] == "put" {
			method = "PUT"
		}
	}
	resp, err := request(method, tag, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 409 {
		return errors.New("item changed, check the current version before retrying")
	}
	if resp.StatusCode/100 != 2 {
		return statusError(resp)
	}
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}

func statusError(resp *http.Response) error {
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return fmt.Errorf("%s: check this machine and its services in Lofn", resp.Status)
	}
	return errors.New(resp.Status)
}
