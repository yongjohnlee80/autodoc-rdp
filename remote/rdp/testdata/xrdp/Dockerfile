# An RDP server to try the client against: the xrdp that Ubuntu ships, and a desktop that is one terminal, so
# that leaving the shell logs out. The login is made up, for a container that is thrown away.
FROM ubuntu:26.04
RUN apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends \
	xrdp xorgxrdp ssl-cert dbus-x11 xterm xclip x11-xserver-utils fonts-dejavu-core imagemagick >/dev/null
# what is hard to draw: a photo's colours, noise that no two pixels share, and small letters
RUN mkdir /pictures && cd /pictures && convert -size 1000x700 -seed 7 plasma:fractal photo.png \
	&& convert -size 1000x700 -seed 3 xc:gray +noise Random noise.png \
	&& convert -size 1000x700 xc:white -font DejaVu-Sans -pointsize 11 -annotate +10+20 "$(seq -f 'Line %g: the quick brown fox, 0123456789 {}[]()<> iIlL1| oO0' 48)" letters.png
RUN useradd -m -s /bin/bash tester && echo 'tester:throwaway' | chpasswd && adduser xrdp ssl-cert
RUN printf '%s\n' 'xsetroot -solid "#204060"' 'echo "$DISPLAY" > ~/display' 'exec xterm -fa "DejaVu Sans Mono" -fs 11 -geometry 90x30+40+40 -bg black -fg white' > /home/tester/.xsession && chown tester /home/tester/.xsession
CMD ["sh", "-c", "make-ssl-cert generate-default-snakeoil --force-overwrite; mkdir -p /run/dbus && dbus-daemon --system; xrdp-sesman; exec xrdp --nodaemon"]
