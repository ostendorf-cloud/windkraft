// SPDX-License-Identifier: Elastic-2.0

package workspace

// GitOutput runs git the way the workspace does, for the tests of its environment.
var GitOutput = (*Workspace).gitOutput
