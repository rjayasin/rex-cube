# Makes asciiquarium keep the terminal's background, which is the sticker's color,
# instead of painting it black. The demo loads this with PERL5OPT.
package TerminalBackground;
use strict;
use warnings;
use Curses;
use Term::Animation;

no warnings 'redefine';
my $init_pair = \&Term::Animation::init_pair;
*Term::Animation::init_pair = sub {
	my ($pair, $color) = @_;
	use_default_colors();
	$init_pair->($pair, $color, -1); # -1 is the terminal's own background
};

1;
