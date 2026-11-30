#!/usr/bin/env python3
# Modified by threel contributors, 2026-11: adapt context output for threel workflow. Original: mini-trellis-v0.3.7, AGPL-3.0.
"""
Get Session Context for AI Agent.

Usage:
    python get_context.py           Output context in text format
    python get_context.py --json    Output context in JSON format
"""

from __future__ import annotations

from common.git_context import main


if __name__ == "__main__":
    main()
