on run argv
	set targetPID to item 1 of argv
	tell application "Music"
		set targetMatches to every track of library playlist 1 whose persistent ID is targetPID
		if (count of targetMatches) is not 1 then error "対象曲を一意に取得できません"
		set targetTrack to item 1 of targetMatches
		if class of targetTrack is not shared track then error "対象曲はクラウド専用shared trackではありません"
		set statusBefore to ""
		try
			set statusBefore to (cloud status of targetTrack) as text
		end try
		download targetTrack
		return targetPID & tab & (name of targetTrack) & tab & statusBefore
	end tell
end run
