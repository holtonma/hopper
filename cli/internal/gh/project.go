package gh

import "context"

const project = `query HopperProject($owner: String!, $number: Int!, $cursor: String) {
  repositoryOwner(login: $owner) {
    ... on ProjectV2Owner {
      projectV2(number: $number) {
        id title url
        fields(first: 50) {
          nodes {
            ... on ProjectV2FieldCommon { id name dataType }
            ... on ProjectV2SingleSelectField { options { id name color description } }
          }
        }
        items(first: 100, after: $cursor, orderBy: {field: POSITION, direction: ASC},
          archivedStates: [ARCHIVED, NOT_ARCHIVED]) {
          pageInfo { hasNextPage endCursor }
          nodes {
            id isArchived
            content {
              __typename
              ... on Issue {
                id number title url state
                repository { nameWithOwner }
                labels(first: 100) { totalCount nodes { name } }
                blockedBy(first: 50) { nodes { id number state repository { nameWithOwner } } }
              }
              ... on PullRequest {
                id number title url state
                repository { nameWithOwner }
                labels(first: 100) { totalCount nodes { name } }
              }
            }
            priority: fieldValueByName(name: "Priority") {
              ... on ProjectV2ItemFieldSingleSelectValue { name }
            }
            status: fieldValueByName(name: "Status") {
              ... on ProjectV2ItemFieldSingleSelectValue { name }
            }
            queue: fieldValueByName(name: "Queue") {
              ... on ProjectV2ItemFieldNumberValue { number }
            }
          }
        }
      }
    }
  }
}`

// ProjectPage returns one page of a project, as GitHub answered; cursor is "" for the first.
// internal/board reads the pages, and is what commands use.
func (c *Client) ProjectPage(ctx context.Context, owner, number, cursor string) (string, error) {
	args := []string{"-f", "owner=" + owner, "-F", "number=" + number}
	if cursor != "" {
		args = append(args, "-f", "cursor="+cursor)
	}
	return c.GraphQL(ctx, project, args...)
}
