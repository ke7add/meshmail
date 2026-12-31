The Windows program icon. Go puts icon_windows_amd64.syso, in the folder
above, into meshmail.exe by itself. To make it again after changing the icon:

    cd winres && x86_64-w64-mingw32-windres -O coff -i icon.rc -o ../icon_windows_amd64.syso
