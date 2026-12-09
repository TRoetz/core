// Package contracts holds Crew's compatibility tests against Windshift's
// public MCP surface. They run in the same CI as Windshift, so a change to
// MCP tool names or risk levels that breaks the agent team fails the PR
// that introduces it. Only test code here may import Windshift internals;
// Crew's runtime code talks to Windshift over MCP/REST only.
package contracts
