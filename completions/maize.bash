# Bash completion for maize.

_maize()
{
	local cur prev command
	COMPREPLY=()
	cur=${COMP_WORDS[COMP_CWORD]}
	prev=
	if (( COMP_CWORD > 0 )); then
		prev=${COMP_WORDS[COMP_CWORD-1]}
	fi
	command=
	if (( COMP_CWORD > 1 )); then
		command=${COMP_WORDS[1]}
	fi

	if (( COMP_CWORD == 1 )); then
		COMPREPLY=( $(compgen -W "inspect review compare watch boot rescue generate migrate check impact observe version help --version" -- "$cur") )
		return
	fi

	case "$prev" in
		--from)
			COMPREPLY=( $(compgen -W "dracut genkernel" -- "$cur") )
			return
			;;
		--storage)
			if [[ $command == boot ]]; then
				COMPREPLY=( $(compgen -W "plain luks lvm luks-lvm" -- "$cur") )
				return
			fi
			;;
		--fs)
			COMPREPLY=( $(compgen -W "ext4 btrfs xfs f2fs" -- "$cur") )
			return
			;;
		--loader)
			COMPREPLY=( $(compgen -W "grub extlinux systemd-boot efi-stub" -- "$cur") )
			return
			;;
		--color)
			COMPREPLY=( $(compgen -W "auto always never" -- "$cur") )
			return
			;;
		--format)
			COMPREPLY=( $(compgen -W "text json" -- "$cur") )
			return
			;;
		--snapshot-consistency)
			COMPREPLY=( $(compgen -W "locked stabilized" -- "$cur") )
			return
			;;
		--modules|--reference-modules|--genkernel|--kernel-tree|--root|--sysfs|--procfs)
			COMPREPLY=( $(compgen -d -- "$cur") )
			return
			;;
		--lvm-snapshots)
			COMPREPLY=( $(compgen -W "classic thin both" -- "$cur") )
			return
			;;
		--cmdline|--watch-log|--initramfs|--boot-disk|--boot-iso|--root-disk|--firmware|--root-xfs|--boot-xfs|--busybox|--btrfs|--lvm|--cryptsetup|--baseline|--history|--reference|--kernel-config|--native|--base|--arise|--config|--old-kconfig|--new-kconfig|--old-config|--new-config|--output)
			COMPREPLY=( $(compgen -f -- "$cur") )
			return
			;;
	esac

	case "$cur" in
		--color=*)
			local value=${cur#--color=}
			COMPREPLY=( $(compgen -W "auto always never" -- "$value") )
			COMPREPLY=( "${COMPREPLY[@]/#/--color=}" )
			return
			;;
		--format=*)
			local value=${cur#--format=}
			COMPREPLY=( $(compgen -W "text json" -- "$value") )
			COMPREPLY=( "${COMPREPLY[@]/#/--format=}" )
			return
			;;
	esac

	local common="--color --config --format --help --procfs --repository --root --snapshot-consistency --sysfs --verbose"
	case "$command" in
		compare)
			COMPREPLY=( $(compgen -W "--target --running --module-release --tui --json --help" -- "$cur") )
			;;
		watch)
			COMPREPLY=( $(compgen -W "--once --unbound --modules --reference-modules --sysfs --kernel-tree --tui --json --help" -- "$cur") )
			;;
		review)
			COMPREPLY=( $(compgen -W "--root --config --baseline --reference --history --module-release --storage --initramfs --unobserved --watch-log --evidence --live --set --kernel-tree --symbol --all --verbose --take --output --tui --json --format --help" -- "$cur") )
			;;
		boot)
			if [[ ${COMP_WORDS[2]} == migrate ]]; then
				COMPREPLY=( $(compgen -W "--from --config --cmdline --kernel-config --device --storage --lv --fs --subvol --json --tui --help" -- "$cur") )
				return
			fi
			COMPREPLY=( $(compgen -W "migrate --verify --boot-disk --boot-iso --root-disk --firmware --timeout --tcg --expect --check --root-xfs --boot-xfs --kernel-config --busybox --device --fs --subvol --cryptsetup --lv --lvm --loader --linux --initrd --microcode --require-built-in --output --json --tui --help" -- "$cur") )
			;;
		rescue)
			COMPREPLY=( $(compgen -W "--native --cryptsetup --btrfs --lvm --lvm-snapshots --kernel-config --require-built-in --base --genkernel --dracut --arise --output --tui --json --format --help" -- "$cur") )
			;;
		inspect|check)
			COMPREPLY=( $(compgen -W "$common" -- "$cur") )
			;;
		generate)
			COMPREPLY=( $(compgen -W "$common --experimental-best-guess --experimental-minimize --kernel-tree --output" -- "$cur") )
			;;
		impact)
			COMPREPLY=( $(compgen -W "$common" -- "$cur") )
			;;
		migrate)
			COMPREPLY=( $(compgen -W "--color --format --help --new-config --new-kconfig --old-config --old-kconfig --procfs --root --verbose" -- "$cur") )
			;;
		observe)
			COMPREPLY=( $(compgen -W "--color --help --output --root --sysfs" -- "$cur") )
			;;
	esac
}

complete -F _maize maize
