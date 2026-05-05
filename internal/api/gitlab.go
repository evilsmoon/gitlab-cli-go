package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Client es el cliente HTTP para la API de GitLab.
type Client struct {
	BaseURL string
	Token   string
	http    *http.Client
}

// Group representa un grupo o subgrupo de GitLab.
type Group struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	FullPath string `json:"full_path"`
}

// Project representa un proyecto/repositorio de GitLab.
type Project struct {
	ID                       int    `json:"id"`
	Name                     string `json:"name"`
	Path                     string `json:"path"`
	PathWithNamespace        string `json:"path_with_namespace"`
	DefaultBranch            string `json:"default_branch"`
	Description              string `json:"description"`
	Visibility               string `json:"visibility"`
	ContainerRegistryEnabled bool   `json:"container_registry_enabled"`
	ForksCount               int    `json:"forks_count"`
	StarsCount               int    `json:"star_count"`
	OpenIssuesCount          int    `json:"open_issues_count"`
}

// Branch representa una rama de un proyecto.
type Branch struct {
	Name string `json:"name"`
}

// CIVariable representa una variable CI/CD de GitLab.
type CIVariable struct {
	Key              string `json:"key"`
	Value            string `json:"value"`
	VariableType     string `json:"variable_type"`
	Protected        bool   `json:"protected"`
	Masked           bool   `json:"masked"`
	Hidden           bool   `json:"hidden"`
	Raw              bool   `json:"raw"`
	EnvironmentScope string `json:"environment_scope"`
	Description      string `json:"description"`
}

// Environment representa un ambiente de GitLab.
type Environment struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	ExternalURL string `json:"external_url"`
}

// NewClient crea un nuevo cliente GitLab.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: baseURL,
		Token:   token,
		http:    &http.Client{},
	}
}

func (c *Client) get(path string, params url.Values) ([]byte, error) {
	u := fmt.Sprintf("%s/api/v4%s", c.BaseURL, path)
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("PRIVATE-TOKEN", c.Token)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return body, nil
}

// ListGroups devuelve todos los grupos accesibles (paginado).
func (c *Client) ListGroups() ([]Group, error) {
	var all []Group
	page := 1
	for {
		params := url.Values{
			"per_page":       {"100"},
			"page":           {strconv.Itoa(page)},
			"all_available":  {"true"},
			"top_level_only": {"false"},
		}
		body, err := c.get("/groups", params)
		if err != nil {
			return nil, err
		}
		var groups []Group
		if err := json.Unmarshal(body, &groups); err != nil {
			return nil, err
		}
		all = append(all, groups...)
		if len(groups) < 100 {
			break
		}
		page++
	}
	return all, nil
}

// ListGroupProjects devuelve los proyectos directos de un grupo (paginado).
func (c *Client) ListGroupProjects(groupID int) ([]Project, error) {
	var all []Project
	page := 1
	for {
		params := url.Values{
			"per_page":          {"100"},
			"page":              {strconv.Itoa(page)},
			"include_subgroups": {"false"},
		}
		body, err := c.get(fmt.Sprintf("/groups/%d/projects", groupID), params)
		if err != nil {
			return nil, err
		}
		var projects []Project
		if err := json.Unmarshal(body, &projects); err != nil {
			return nil, err
		}
		all = append(all, projects...)
		if len(projects) < 100 {
			break
		}
		page++
	}
	return all, nil
}

// GetProject obtiene un proyecto por su path codificado (grupo%2Fnombre).
func (c *Client) GetProject(encodedPath string) (*Project, error) {
	body, err := c.get("/projects/"+encodedPath, nil)
	if err != nil {
		return nil, err
	}
	var p Project
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// DeleteProject elimina permanentemente un proyecto vía API.
func (c *Client) DeleteProject(projectID int) error {
	u := fmt.Sprintf("%s/api/v4/projects/%d", c.BaseURL, projectID)
	req, err := http.NewRequest("DELETE", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ListProjectVariables devuelve todas las variables CI/CD de un proyecto.
func (c *Client) ListProjectVariables(projectID int) ([]CIVariable, error) {
	var all []CIVariable
	page := 1
	for {
		params := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		body, err := c.get(fmt.Sprintf("/projects/%d/variables", projectID), params)
		if err != nil {
			return nil, err
		}
		var vars []CIVariable
		if err := json.Unmarshal(body, &vars); err != nil {
			return nil, err
		}
		all = append(all, vars...)
		if len(vars) < 100 {
			break
		}
		page++
	}
	return all, nil
}

// CreateVariable crea una nueva variable CI/CD en el proyecto.
func (c *Client) CreateVariable(projectID int, v CIVariable) error {
	scope := v.EnvironmentScope
	if scope == "" {
		scope = "*"
	}
	params := url.Values{
		"key":               {v.Key},
		"value":             {v.Value},
		"variable_type":     {v.VariableType},
		"protected":         {strconv.FormatBool(v.Protected)},
		"masked":            {strconv.FormatBool(v.Masked)},
		"hidden":            {strconv.FormatBool(v.Hidden)},
		"raw":               {strconv.FormatBool(v.Raw)},
		"environment_scope": {scope},
		"description":       {v.Description},
	}
	u := fmt.Sprintf("%s/api/v4/projects/%d/variables", c.BaseURL, projectID)
	req, _ := http.NewRequest("POST", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// UpdateVariable actualiza una variable CI/CD existente.
func (c *Client) UpdateVariable(projectID int, key, envScope string, v CIVariable) error {
	if envScope == "" {
		envScope = "*"
	}
	params := url.Values{
		"value":             {v.Value},
		"variable_type":     {v.VariableType},
		"protected":         {strconv.FormatBool(v.Protected)},
		"masked":            {strconv.FormatBool(v.Masked)},
		"hidden":            {strconv.FormatBool(v.Hidden)},
		"raw":               {strconv.FormatBool(v.Raw)},
		"environment_scope": {envScope},
		"description":       {v.Description},
	}
	encoded := url.PathEscape(key)
	u := fmt.Sprintf("%s/api/v4/projects/%d/variables/%s", c.BaseURL, projectID, encoded)
	req, _ := http.NewRequest("PUT", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// DeleteVariable elimina una variable CI/CD del proyecto.
func (c *Client) DeleteVariable(projectID int, key, envScope string) error {
	if envScope == "" {
		envScope = "*"
	}
	encoded := url.PathEscape(key)
	u := fmt.Sprintf("%s/api/v4/projects/%d/variables/%s?filter[environment_scope]=%s",
		c.BaseURL, projectID, encoded, url.QueryEscape(envScope))
	req, _ := http.NewRequest("DELETE", u, nil)
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

// CreateEnvironment crea un nuevo ambiente en un proyecto.
func (c *Client) CreateEnvironment(projectID int, name, externalURL string) error {
	params := url.Values{
		"name": {name},
	}
	if externalURL != "" {
		params.Set("external_url", externalURL)
	}
	u := fmt.Sprintf("%s/api/v4/projects/%d/environments", c.BaseURL, projectID)
	req, _ := http.NewRequest("POST", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ListEnvironments devuelve los ambientes del proyecto.
func (c *Client) ListEnvironments(projectID int) ([]Environment, error) {
	var all []Environment
	page := 1
	for {
		params := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		body, err := c.get(fmt.Sprintf("/projects/%d/environments", projectID), params)
		if err != nil {
			return nil, err
		}
		var envs []Environment
		if err := json.Unmarshal(body, &envs); err != nil {
			return nil, err
		}
		all = append(all, envs...)
		if len(envs) < 100 {
			break
		}
		page++
	}
	return all, nil
}

// UpdateEnvironment actualiza nombre/url de un ambiente.
func (c *Client) UpdateEnvironment(projectID, envID int, name, externalURL string) error {
	params := url.Values{
		"name": {name},
	}
	if externalURL != "" {
		params.Set("external_url", externalURL)
	}
	u := fmt.Sprintf("%s/api/v4/projects/%d/environments/%d", c.BaseURL, projectID, envID)
	req, _ := http.NewRequest("PUT", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// DeleteEnvironment elimina un ambiente del proyecto.
func (c *Client) DeleteEnvironment(projectID, envID int) error {
	u := fmt.Sprintf("%s/api/v4/projects/%d/environments/%d", c.BaseURL, projectID, envID)
	req, _ := http.NewRequest("DELETE", u, nil)
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ProtectBranch protege una rama del proyecto destino.
// Por defecto: push y merge solo Maintainer (40), sin force push.
func (c *Client) ProtectBranch(projectID int, branch string) error {
	params := url.Values{
		"name":               {branch},
		"push_access_level":  {"40"},
		"merge_access_level": {"40"},
		"allow_force_push":   {"false"},
	}
	u := fmt.Sprintf("%s/api/v4/projects/%d/protected_branches", c.BaseURL, projectID)
	req, _ := http.NewRequest("POST", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// RenameProject renombra un proyecto (name y path).
func (c *Client) RenameProject(projectID int, newName, newPath string) error {
	params := url.Values{
		"name": {newName},
		"path": {newPath},
	}
	u := fmt.Sprintf("%s/api/v4/projects/%d", c.BaseURL, projectID)
	req, _ := http.NewRequest("PUT", u, strings.NewReader(params.Encode()))
	req.Header.Set("PRIVATE-TOKEN", c.Token)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// ListBranches devuelve todas las ramas de un proyecto.
func (c *Client) ListBranches(projectID int) ([]Branch, error) {
	var all []Branch
	page := 1
	for {
		params := url.Values{
			"per_page": {"100"},
			"page":     {strconv.Itoa(page)},
		}
		body, err := c.get(fmt.Sprintf("/projects/%d/repository/branches", projectID), params)
		if err != nil {
			return nil, err
		}
		var branches []Branch
		if err := json.Unmarshal(body, &branches); err != nil {
			return nil, err
		}
		all = append(all, branches...)
		if len(branches) < 100 {
			break
		}
		page++
	}
	return all, nil
}
