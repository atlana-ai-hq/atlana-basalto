#!/bin/sh
# Hands atlana's normalized hook event (atlana ADR 0022) to basalto, for any
# agent. basalto record always exits 0, so recording never blocks the agent.
exec basalto record --input atlana
