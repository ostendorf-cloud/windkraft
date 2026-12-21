// SPDX-License-Identifier: Elastic-2.0

package setup

// DropArchive removes a pinned download, as if the pin of an architecture were missing.
func (s *Setup) DropArchive(agent, arch string) { delete(s.v.Agents[agent].Archives, arch) }
