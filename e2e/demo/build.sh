#!/bin/sh
# Builds the demo video from what `make demo` recorded in .cache/demo: the
# walk-through from concat.txt (each frame's time, with the fast-forward
# spans already shortened), then the intro card fading into it and it into
# the outro card. The cards are animated: frame folders card-intro and
# card-outro at 60 frames a second, each as long as its frames. Writes <name>.mp4 (1920 x 1080, 60 fps, H.264) and a
# contact sheet, <name>-sheet.png, one frame every two seconds.
set -eu
out=${1:?usage: build.sh <demo folder> [name] [music file]}
name=${2:-foreman-demo}
music=${3:+$(realpath "$3")}
command -v ffmpeg >/dev/null || { echo "make demo needs ffmpeg on this host, for example: sudo apt install ffmpeg"; exit 1; }
cd "$out"

frames() { awk "BEGIN{print $(ls "$1" | wc -l) / 60}"; }
intro=$(frames card-intro)   # seconds the intro card shows, its fade included
outro=$(frames card-outro)   # seconds the outro card shows
fade_in=0.5
fade_out=0.6

ffmpeg -loglevel error -y -f concat -safe 0 -i concat.txt \
	-vf "fps=60,scale=1920:1080:flags=lanczos,format=yuv420p" -c:v libx264 -preset slow -crf 16 -tune animation walk.mp4
walk=$(ffprobe -v error -show_entries format=duration -of csv=p=0 walk.mp4)
second=$(awk "BEGIN{print $intro - $fade_in + $walk - $fade_out}")
end=$(awk "BEGIN{print $second + $outro - 0.5}")

ffmpeg -loglevel error -y \
	-framerate 60 -i card-intro/%04d.jpg -i walk.mp4 -framerate 60 -i card-outro/%04d.jpg \
	-filter_complex "[0]fps=60,format=yuv420p,setsar=1,settb=1/60[i];[1]fps=60,format=yuv420p,setsar=1,settb=1/60[w];[2]fps=60,format=yuv420p,setsar=1,settb=1/60[o];[i][w]xfade=transition=fade:duration=$fade_in:offset=$(awk "BEGIN{print $intro - $fade_in}")[a];[a][o]xfade=transition=fade:duration=$fade_out:offset=$second,fade=t=out:st=$end:d=0.5" \
	-c:v libx264 -preset slow -crf 16 -pix_fmt yuv420p -r 60 -movflags +faststart "$name.mp4"
rows=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$name.mp4" | awk '{print int(($1 / 2 + 4) / 5)}')
ffmpeg -loglevel error -y -i "$name.mp4" -vf "fps=1/2,scale=480:-1,tile=5x$rows" -frames:v 1 "$name-sheet.png"
rm walk.mp4

# The music, when given: evened out to -16 LUFS with peaks under -1 dBFS, a
# short fade in, and cut to the video's length. A track is made for one cut's
# length (e2e/demo/music-plan.json), so a different length gets a warning.
if [ -n "$music" ]; then
	video=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$name.mp4")
	track=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$music")
	if awk "BEGIN{d = $track - $video; exit !(d > 0.5 || d < -0.5)}"; then
		echo "warning: the music runs $track seconds and the video $video; it was made for another cut"
	fi
	loud=$(ffmpeg -nostats -i "$music" -af ebur128 -f null - 2>&1 | awk '/^ +I:/{v = $2} END{print v}')
	ffmpeg -loglevel error -y -i "$name.mp4" -i "$music" -map 0:v -map 1:a -c:v copy \
		-af "volume=$(awk "BEGIN{print -16 - ($loud)}")dB,alimiter=limit=0.89:level=false,afade=t=in:d=0.5" \
		-c:a aac -b:a 192k -shortest -movflags +faststart "$name-music.mp4"
	mv "$name-music.mp4" "$name.mp4"
fi
printf '%s: %s seconds\n' "$out/$name.mp4" "$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$name.mp4")"
