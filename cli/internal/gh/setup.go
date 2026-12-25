package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// What hopper init and hopper doctor ask and change: who is logged in, the owner's projects, and the
// project's fields. The same as gh.sh sent them, so the mock answers them by name.

const (
	viewer = `query HopperViewer { viewer { login } }`

	owner = `query HopperOwner($owner: String!) {
  repositoryOwner(login: $owner) {
    id
    ... on User { projectsV2(first: 100) { nodes { id number title } } }
    ... on Organization { projectsV2(first: 100) { nodes { id number title } } }
  }
}`

	createProject = `mutation HopperCreateProject($ownerId: ID!, $title: String!) {
  createProjectV2(input: {ownerId: $ownerId, title: $title}) { projectV2 { id number } }
}`

	// These two take a list of option objects, so they are sent whole on stdin.
	createField = `mutation HopperCreateField($project: ID!, $name: String!, $type: ProjectV2CustomFieldType!, $options: [ProjectV2SingleSelectFieldOptionInput!]) {
  createProjectV2Field(input: {projectId: $project, name: $name, dataType: $type,
    singleSelectOptions: $options}) { projectV2Field { ... on ProjectV2FieldCommon { id } } }
}`

	updateOptions = `mutation HopperUpdateOptions($field: ID!, $options: [ProjectV2SingleSelectFieldOptionInput!]) {
  updateProjectV2Field(input: {fieldId: $field, singleSelectOptions: $options}) {
    projectV2Field { ... on ProjectV2FieldCommon { id } }
  }
}`
)

// FieldOption is an option of a single-select field as it is sent: one that is there already keeps
// its ID.
type FieldOption struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// Owner is a GitHub user or organization, with its projects.
type Owner struct {
	ID       string
	Projects []OwnedProject
}

// OwnedProject is a project of an owner.
type OwnedProject struct {
	Number int
	Title  string
}

// AuthProblem returns why gh can't be used for Projects, or "": not logged in, or a token without the
// project scope. A token that lists no scopes (GH_TOKEN, an app's) is left to the API.
func (c *Client) AuthProblem(ctx context.Context) string {
	var said bytes.Buffer
	out, err := c.quiet(ctx, c.one, &said, "auth", "status")
	if err != nil {
		return "gh is not logged in. Run: gh auth login"
	}
	for _, line := range strings.Split(out+"\n"+said.String(), "\n") {
		if strings.Contains(strings.ToLower(line), "token scopes:") {
			if strings.Contains(line, "'project'") {
				return ""
			}
			return "gh's token lacks the project scope. Run: gh auth refresh -s project"
		}
	}
	return ""
}

// Viewer returns the login that gh uses.
func (c *Client) Viewer(ctx context.Context) (string, error) {
	return c.GraphQL(ctx, viewer, "--jq", ".data.viewer.login")
}

// Owner returns a user or an organization, with its projects. An owner GitHub doesn't know has no ID.
func (c *Client) Owner(ctx context.Context, login string) (Owner, error) {
	text, err := c.GraphQL(ctx, owner, "-f", "owner="+login)
	if err != nil {
		return Owner{}, err
	}
	var answer struct {
		Data struct {
			RepositoryOwner *struct {
				ID         string
				ProjectsV2 *struct {
					Nodes []*OwnedProject
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return Owner{}, err
	}
	var o Owner
	if ro := answer.Data.RepositoryOwner; ro != nil {
		o.ID = ro.ID
		if ro.ProjectsV2 != nil {
			for _, p := range ro.ProjectsV2.Nodes {
				if p != nil {
					o.Projects = append(o.Projects, *p)
				}
			}
		}
	}
	return o, nil
}

// CreateProject makes a project for an owner, and returns its number, or 0 when GitHub didn't say.
func (c *Client) CreateProject(ctx context.Context, ownerID, title string) (int, error) {
	text, err := c.GraphQL(ctx, createProject, "-f", "ownerId="+ownerID, "-f", "title="+title)
	if err != nil {
		return 0, err
	}
	var answer struct {
		Data struct {
			CreateProjectV2 *struct {
				ProjectV2 *struct{ Number int }
			}
		}
	}
	if json.Unmarshal([]byte(text), &answer) != nil || answer.Data.CreateProjectV2 == nil || answer.Data.CreateProjectV2.ProjectV2 == nil {
		return 0, nil
	}
	return answer.Data.CreateProjectV2.ProjectV2.Number, nil
}

// CreateField adds a field to the project; options are nil for one that isn't single-select.
func (c *Client) CreateField(ctx context.Context, project, name, kind string, options []FieldOption) error {
	type variables struct {
		Project string        `json:"project"`
		Name    string        `json:"name"`
		Type    string        `json:"type"`
		Options []FieldOption `json:"options"`
	}
	return c.writeBody(ctx, struct {
		Query     string    `json:"query"`
		Variables variables `json:"variables"`
	}{createField, variables{project, name, kind, options}})
}

// UpdateOptions sets all the options of a single-select field.
func (c *Client) UpdateOptions(ctx context.Context, field string, options []FieldOption) error {
	type variables struct {
		Field   string        `json:"field"`
		Options []FieldOption `json:"options"`
	}
	return c.writeBody(ctx, struct {
		Query     string    `json:"query"`
		Variables variables `json:"variables"`
	}{updateOptions, variables{field, options}})
}

// writeBody sends a mutation whose variables are JSON on stdin, once, as gql_json did. What gh says
// goes to the user.
func (c *Client) writeBody(ctx context.Context, body any) error {
	text, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	_, err = proc.Run(context.WithoutCancel(ctx), proc.Cmd{Name: c.program, Args: []string{"api", "graphql", "--input", "-"},
		Stdin: bytes.NewReader(text), Stderr: c.env.Stderr, Unset: proc.HopperOnly, Timeout: c.one})
	c.slow(c.one, err)
	return err
}
