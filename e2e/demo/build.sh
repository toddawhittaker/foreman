#!/bin/sh
# Builds the demo video from what `make demo` recorded in .cache/demo: the
# walk-through from concat.txt (each frame's time, with the fast-forward
# spans already shortened), then the intro card fading into it and it into
# the outro card. Writes .cache/demo/foreman-demo.mp4 (1920 x 1080, 60 fps,
# H.264) and a contact sheet, sheet.png, one frame every two seconds.
set -eu
out=${1:?usage: build.sh <demo folder>}
command -v ffmpeg >/dev/null || { echo "make demo needs ffmpeg on this host, for example: sudo apt install ffmpeg"; exit 1; }
cd "$out"

intro=3     # seconds the intro card shows, its fade included
outro=4     # seconds the outro card shows
fade_in=0.5
fade_out=0.6

ffmpeg -loglevel error -y -f concat -safe 0 -i concat.txt \
	-vf "fps=60,scale=1920:1080:flags=lanczos,format=yuv420p" -c:v libx264 -preset slow -crf 16 -tune animation walk.mp4
walk=$(ffprobe -v error -show_entries format=duration -of csv=p=0 walk.mp4)
second=$(awk "BEGIN{print $intro - $fade_in + $walk - $fade_out}")
end=$(awk "BEGIN{print $second + $outro - 0.5}")

ffmpeg -loglevel error -y \
	-loop 1 -t "$intro" -framerate 60 -i card-intro.png -i walk.mp4 -loop 1 -t "$outro" -framerate 60 -i card-outro.png \
	-filter_complex "[0]fps=60,format=yuv420p,setsar=1,settb=1/60[i];[1]fps=60,format=yuv420p,setsar=1,settb=1/60[w];[2]fps=60,format=yuv420p,setsar=1,settb=1/60[o];[i][w]xfade=transition=fade:duration=$fade_in:offset=$(awk "BEGIN{print $intro - $fade_in}")[a];[a][o]xfade=transition=fade:duration=$fade_out:offset=$second,fade=t=out:st=$end:d=0.5" \
	-c:v libx264 -preset slow -crf 16 -pix_fmt yuv420p -r 60 -movflags +faststart foreman-demo.mp4
ffmpeg -loglevel error -y -i foreman-demo.mp4 -vf "fps=1/2,scale=480:-1,tile=5x7" -frames:v 1 sheet.png
rm walk.mp4
printf '%s: %s seconds\n' "$out/foreman-demo.mp4" "$(ffprobe -v error -show_entries format=duration -of csv=p=0 foreman-demo.mp4)"
