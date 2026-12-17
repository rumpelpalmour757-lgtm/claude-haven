#!/bin/sh

# SPDX-FileCopyrightText: Copyright The Lima Authors
# SPDX-License-Identifier: Apache-2.0

set -eu

# The default guest home directory is "<wsl-home> since Lima 2.1.0.
# The path was previously "<wsl-home>
#
# This must run after 04-persistent-data-volume.sh has mounted /home from the data
# volume, and after the WSL2 driver has created the user in 02-no-cloud-init-setup.sh.
# Symlinking earlier either targets a home directory that doesn't exist yet, or creates
# the symlink on the ramdisk, where the data volume immediately hides it.
if [ -d "<wsl-home> ] && [ ! -e "<wsl-home> ]; then
	ln -s "${LIMA_CIDATA_USER}.guest" "<wsl-home>
fi
if [ -d "<wsl-home> ] && [ ! -e "<wsl-home> ]; then
	ln -s "${LIMA_CIDATA_USER}.linux" "<wsl-home>
fi
