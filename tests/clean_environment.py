# SPDX-License-Identifier: Elastic-2.0
"""Deletes every GIT_* variable of the environment on import.

A test started from a Git hook inherits variables such as GIT_DIR and
GIT_INDEX_FILE, and git then works on the repository of the hook instead of the
temporary one of the test. Every test module that runs git imports this one.
"""

import os

for name in [name for name in os.environ if name.startswith("GIT_")]:
    del os.environ[name]
