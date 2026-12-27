// Keycloak groups and their members through the Admin REST API.

package keycloak

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
)

// groupPageSize is the page size when listing group children and members.
const groupPageSize = 100

// Group is the part of Keycloak's GroupRepresentation that Respawn reads.
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// FindTopLevelGroup returns the top-level group with exactly this name, or nil if none exists.
// Keycloak's search also returns the parents of matching subgroups, so the result is
// filtered by path.
func (c *Client) FindTopLevelGroup(ctx context.Context, name string) (*Group, error) {
	query := url.Values{"search": {name}, "exact": {"true"}, "briefRepresentation": {"true"}}
	response, err := c.callAdmin(ctx, http.MethodGet, "/groups", query, nil)
	if err != nil {
		return nil, err
	}
	if !response.isSuccess() {
		return nil, response.errorFor()
	}
	var groups []Group
	if err := json.Unmarshal(response.Body, &groups); err != nil {
		return nil, fmt.Errorf("%w: reading group list: %w", ErrUnavailable, err)
	}
	for i := range groups {
		if groups[i].Path == "/"+name {
			return &groups[i], nil
		}
	}
	return nil, nil
}

// createGroup posts a group and returns the new ID from the Location header; parentPath is the path of the parent
// group, empty for the top level. The body carries only the name: an id would make Keycloak move an existing group.
func (c *Client) createGroup(ctx context.Context, parentPath, name string) (string, error) {
	apiPath := "/groups"
	var neededPaths []string
	if parentPath != "" {
		apiPath, neededPaths = parentPath+"/children", []string{parentPath}
	}
	response, err := c.callAdmin(ctx, http.MethodPost, apiPath, nil, map[string]any{"name": name})
	if err != nil {
		return "", err
	}
	switch {
	case response.isSuccess():
		location := response.Header.Get("Location")
		groupID := path.Base(location)
		if location == "" || groupID == "." || groupID == "/" {
			return "", fmt.Errorf("%w: create group answered without Location", ErrUnavailable)
		}
		return groupID, nil
	case response.Status == http.StatusNotFound:
		return "", c.confirmMissing(ctx, response, neededPaths...)
	case response.Status == http.StatusConflict:
		return "", ErrGroupNameTaken
	}
	return "", response.errorFor()
}

// CreateTopLevelGroup creates a top-level group and returns its ID; ErrGroupNameTaken if the name exists.
func (c *Client) CreateTopLevelGroup(ctx context.Context, name string) (string, error) {
	return c.createGroup(ctx, "", name)
}

// CreateChildGroup creates a subgroup below parentID and returns its ID;
// ErrGroupNameTaken if a sibling has the name, ErrNotFound for an unknown parent.
func (c *Client) CreateChildGroup(ctx context.Context, parentID, name string) (string, error) {
	return c.createGroup(ctx, groupPathOf(parentID), name)
}

// ListChildGroups returns all direct subgroups of a group, paging through Keycloak's answers.
func (c *Client) ListChildGroups(ctx context.Context, parentID string) ([]Group, error) {
	var children []Group
	apiPath := groupPathOf(parentID) + "/children"
	for first := 0; ; first += groupPageSize {
		page, err := fetchPage[Group](ctx, c, apiPath, first)
		if err != nil {
			return nil, err
		}
		children = append(children, page...)
		if len(page) < groupPageSize {
			return children, nil
		}
	}
}

// ListGroupMembers returns all users that are direct members of a group, paging through Keycloak's answers.
func (c *Client) ListGroupMembers(ctx context.Context, groupID string) ([]AdminUser, error) {
	var members []AdminUser
	apiPath := groupPathOf(groupID) + "/members"
	for first := 0; ; first += groupPageSize {
		page, err := fetchPage[AdminUser](ctx, c, apiPath, first)
		if err != nil {
			return nil, err
		}
		members = append(members, page...)
		if len(page) < groupPageSize {
			return members, nil
		}
	}
}

// fetchPage reads one page (groupPageSize entries starting at first) of a paged list endpoint.
func fetchPage[Entry any](ctx context.Context, c *Client, apiPath string, first int) ([]Entry, error) {
	query := url.Values{
		"first":               {strconv.Itoa(first)},
		"max":                 {strconv.Itoa(groupPageSize)},
		"briefRepresentation": {"true"},
	}
	response, err := c.callAdmin(ctx, http.MethodGet, apiPath, query, nil)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusNotFound {
		return nil, c.confirmNotFound(ctx, response)
	}
	if !response.isSuccess() {
		return nil, response.errorFor()
	}
	var page []Entry
	if err := json.Unmarshal(response.Body, &page); err != nil {
		return nil, fmt.Errorf("%w: reading list: %w", ErrUnavailable, err)
	}
	return page, nil
}

// RenameGroup changes the name of a group. It reads the whole group and sends it back with the
// new name, so attributes and other fields stay. ErrGroupNameTaken if a sibling has the name.
func (c *Client) RenameGroup(ctx context.Context, groupID, name string) error {
	groupPath := groupPathOf(groupID)
	response, err := c.callAdmin(ctx, http.MethodGet, groupPath, nil, nil)
	if err != nil {
		return err
	}
	if response.Status == http.StatusNotFound {
		return c.confirmNotFound(ctx, response)
	}
	if !response.isSuccess() {
		return response.errorFor()
	}
	var representation map[string]any
	if err := json.Unmarshal(response.Body, &representation); err != nil || representation == nil {
		return fmt.Errorf("%w: reading group", ErrUnavailable)
	}
	representation["name"] = name
	response, err = c.callAdmin(ctx, http.MethodPut, groupPath, nil, representation)
	if err != nil {
		return err
	}
	switch {
	case response.isSuccess():
		return nil
	case response.Status == http.StatusNotFound:
		return c.confirmMissing(ctx, response, groupPath)
	case response.Status == http.StatusConflict:
		return ErrGroupNameTaken
	}
	return response.errorFor()
}

// DeleteGroup deletes a group with its subgroups; a group that is already gone counts as success.
func (c *Client) DeleteGroup(ctx context.Context, groupID string) error {
	groupPath := groupPathOf(groupID)
	response, err := c.callAdmin(ctx, http.MethodDelete, groupPath, nil, nil)
	if err != nil {
		return err
	}
	return c.checkRemoval(ctx, response, groupPath)
}

// checkRemoval reads the answer to a DELETE: what is really gone (see confirmMissing) needs no removing and counts as
// success.
func (c *Client) checkRemoval(ctx context.Context, response *adminResponse, neededPaths ...string) error {
	switch {
	case response.isSuccess():
		return nil
	case response.Status != http.StatusNotFound:
		return response.errorFor()
	}
	if err := c.confirmMissing(ctx, response, neededPaths...); !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// AddUserToGroup makes a user a member of a group (idempotent); ErrNotFound for an unknown user or group.
func (c *Client) AddUserToGroup(ctx context.Context, subject, groupID string) error {
	response, err := c.callAdmin(ctx, http.MethodPut, userGroupPath(subject, groupID), nil, nil)
	if err != nil {
		return err
	}
	switch {
	case response.isSuccess():
		return nil
	case response.Status == http.StatusNotFound:
		return c.confirmMissing(ctx, response, userPathOf(subject), groupPathOf(groupID))
	}
	return response.errorFor()
}

// RemoveUserFromGroup removes a user from a group; a user who is not a member (or is gone) counts as success.
func (c *Client) RemoveUserFromGroup(ctx context.Context, subject, groupID string) error {
	response, err := c.callAdmin(ctx, http.MethodDelete, userGroupPath(subject, groupID), nil, nil)
	if err != nil {
		return err
	}
	return c.checkRemoval(ctx, response, userPathOf(subject), groupPathOf(groupID))
}

// userGroupPath is the Admin API path of a user's membership in a group.
func userGroupPath(subject, groupID string) string {
	return userPathOf(subject) + groupPathOf(groupID)
}

// groupPathOf is the Admin API path of a group; below a user it is the membership.
func groupPathOf(groupID string) string {
	return "/groups/" + url.PathEscape(groupID)
}
