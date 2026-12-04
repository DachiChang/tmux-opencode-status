# Raw recording of the demo server. scenario.sh play drives every action and logs
# timestamps to /private/tmp/ocdemo/scenario.log; make-assets.sh cuts the README GIF
# and screenshots from this file. Run from the repository root:
#   vhs scripts/demo/record.tape & scripts/demo/scenario.sh play
Output "/private/tmp/ocdemo/raw.mp4"

Set FontFamily "JetBrainsMono Nerd Font"
Set FontSize 15
Set Width 1440
Set Height 840
Set Padding 16
Set Framerate 30
Set Theme "Builtin Dark"

Hide
Type "exec env -u TMUX tmux -L ocdemo attach -t demo"
Enter
Sleep 2s
Show

Sleep 300s
