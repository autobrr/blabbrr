package simnet

type line struct {
	speaker int
	text    string
}

const speakersPerTalk = 4

const releaseMark = "{release}"

var loungeTalks = [][]line{
	{
		{0, "day six of the sourdough starter and it has finally doubled"},
		{1, "congratulations, you now own a very slow pet"},
		{2, "does it have a name? ours is called Doug"},
		{0, "not yet. first it has to survive the weekend"},
		{1, "feed it before you leave and put it in the fridge. mine has come back from two weeks of that"},
	},
	{
		{0, "just moved everything on the home server to docker, wish me luck"},
		{1, "luck. did you write down which ports you used?"},
		{0, "yes, in a text file, on the home server"},
		{2, "so close"},
		{1, "I keep mine in git, or I would never know why port 8099 is a thing"},
	},
	{
		{0, "book club is on thursday, we are up to chapter nine"},
		{1, "I finished it last night, so I will say nothing and smile"},
		{2, "please do, I am still on chapter four"},
		{0, "four is fine, the first half of the evening is about the snacks anyway"},
		{3, "who is bringing the lemon cake this time?"},
		{1, "me, if the oven cooperates"},
	},
	{
		{0, "do hardlinks work across two pools? my backup folder just doubled in size"},
		{1, "hardlinks only work inside one filesystem, so a second pool means a full copy"},
		{0, "that explains it. it was tiny until I moved the photos"},
		{2, "keep the new backup on the same filesystem as the last one and it shrinks again"},
		{0, "did that, down from 900 GB to 210. thank you both"},
	},
	{
		{0, "there is one tomato on the balcony plant. one. I have never been so proud"},
		{1, "send a picture when it turns red"},
		{2, "mine split after the rain, water them a little every day instead of a lot on sunday"},
		{0, "noted. the tomato thanks you"},
	},
	{
		{0, "my first patch to an open source project got merged today!"},
		{1, "congratulations! what did it change?"},
		{0, "one comma in the manual. I read that page forty times before I dared to send it"},
		{2, "that is how most of us started, mine was a broken link"},
		{3, "typo fixes are the best ones to review, keep them coming"},
	},
	{
		{0, "rode to work for the first time since autumn, forgot how much of it is uphill"},
		{1, "both ways, somehow"},
		{2, "mine had a winter in the shed, and the chain sounded like a drawer full of spoons until I oiled it"},
		{0, "now that you say it, there is a certain spoon quality"},
		{2, "two drops of oil, then wipe it off again. people always skip the wiping"},
	},
	{
		{0, "finished soldering the keyboard. every key works except the one I need for my password"},
		{1, "change the password"},
		{2, "when mine did that it was a cold joint, one more second with the iron fixed it"},
		{0, "it was a cold joint"},
		{1, "changing the password would have been faster"},
	},
	{
		{0, releaseMark + " is out, has anyone tried it yet?"},
		{1, "running it since this morning, the upgrade took about a minute"},
		{2, "read the notes first, the config file has moved"},
		{0, "does it bring the old one along?"},
		{2, "it does, and it leaves a copy next to it"},
	},
	{
		{0, "there is an owl in the garden again, third night in a row"},
		{1, "what kind?"},
		{0, "small, round and deeply unimpressed"},
		{2, "try recording the call, they are easier to tell apart by sound than by looks"},
		{1, "now I want a garden"},
	},
	{
		{0, "how do you all keep up with issues on a project you only work on at weekends?"},
		{1, "labels, and a pinned note that says weekends only. people are kinder than you expect once they know"},
		{2, "I answer the easy ones first so the list looks shorter"},
		{1, "that too"},
		{0, "pinned note is up. one person already wrote back to say take your time"},
	},
	{
		{0, "the 3d printer has been going for eleven hours and so far it has made a very nice bowl of spaghetti"},
		{1, "is the bed level?"},
		{2, "I got spaghetti from a drafty window once. moved the printer across the room and it has behaved ever since"},
		{0, "moving it is. the spaghetti goes on the shelf with the others"},
	},
	{
		{0, "we are two strings away from a full finnish translation"},
		{1, "which two?"},
		{0, "one is a pun, and the other is a pun about the first one"},
		{2, "leave the puns out and say what the buttons do, nobody will miss them"},
		{1, "I will miss them"},
	},
	{
		{0, "clear sky for once, I can see the rings of saturn from the kitchen window"},
		{1, "what are you looking through?"},
		{0, "a secondhand telescope with a wobbly leg and two books under it"},
		{2, "let it cool down outside for half an hour first, the picture gets a lot steadier"},
		{3, "and use books about astronomy, for luck"},
	},
	{
		{0, "the office kettle has a firmware update"},
		{1, "why does a kettle need the internet?"},
		{2, "so it can tell you that it is boiling while you are standing next to it"},
		{0, "it restarted halfway through my tea"},
		{1, "time to roll back to the previous kettle"},
	},
	{
		{0, "I have been knitting the same sock since october"},
		{1, "the left one or the right one?"},
		{0, "that is a question for the second sock"},
		{2, "start both at once on one long needle, then you finish a pair or nothing"},
		{0, "nothing it is, then"},
	},
	{
		{0, "the train is standing still in a field again, please send crosswords"},
		{1, "seven letters, two rails and a timetable"},
		{0, "railway"},
		{2, "arrived has seven letters too, but let's not get ahead of ourselves"},
		{0, "we are moving! backwards, but moving"},
	},
	{
		{0, "scanned the last of my grandmother's photos today, just over two thousand of them"},
		{1, "what did you do about the names? half of ours say me and the dog on the back and nothing else"},
		{0, "asked my aunt. she remembered everyone, dogs included, and told me three stories I had never heard, so the afternoon went very quickly"},
		{2, "write the names into the picture files and not only the folder names, folders get renamed"},
		{1, "doing that this weekend, thanks"},
	},
	{
		{0, "is " + releaseMark + " worth the upgrade, or should I wait for the next one?"},
		{1, "no rush, most of it is under the hood"},
		{2, "the new search is much nicer, that alone was worth it to me"},
		{0, "search it is, upgrading after lunch"},
	},
	{
		{0, "board game night went on until two. we got through half of the rules"},
		{1, "the one with the tiny wooden sheep?"},
		{0, "the one with four hundred tiny wooden sheep"},
		{2, "read the rules aloud before everyone arrives, it saves an hour"},
		{1, "but the arguing is the game"},
	},
	{
		{0, "the weather station on my roof says 84 degrees. the thermometer in the window says 6"},
		{1, "is the sensor in the sun?"},
		{0, "it is raining"},
		{2, "then there is water in the connector. dry it, add a bit of grease, and leave a loop in the cable below the plug so that the drops fall off there instead of running inside"},
		{0, "it was the connector. back to a believable 6"},
	},
	{
		{0, "spent the whole evening drawing a 16 by 16 icon of a cloud"},
		{1, "how did it come out?"},
		{0, "like a potato with ambitions"},
		{2, "darken the bottom row and leave the top corners empty, works every time"},
		{0, "you are right, it is a cloud now"},
	},
	{
		{0, "the cat has learned to turn off my monitor"},
		{1, "is the button on the front?"},
		{0, "yes, and exactly at nose height"},
		{2, "a bottle cap taped over it saved me"},
		{0, "the cap is on. she is looking at the power strip now"},
	},
	{
		{0, "what do you all listen to while you work?"},
		{1, "rain sounds, which is silly because it is raining"},
		{2, "the same song forty times, until the bug is gone"},
		{3, "nothing, and then I notice the fridge"},
		{0, "fridge it is"},
	},
	{
		{0, "trying a light theme in my editor for a week to see what happens"},
		{1, "and?"},
		{0, "I can see all the dust on the screen"},
		{2, "let it follow the system, light by day and dark by night"},
		{0, "now the dust has a schedule"},
	},
	{
		{0, "someone sent a patch that deletes four hundred lines and nothing broke"},
		{1, "those are the best days"},
		{2, "did you find out what the lines were for?"},
		{0, "a comment from years ago said temporary"},
		{2, "I have one of those. it has its own birthday by now"},
	},
}

var helpTalks = [][]line{
	{
		{0, "my docker container forgets its settings every time I update it, what am I missing?"},
		{1, "is the data folder on a volume? anything outside one is thrown away with the old container"},
		{0, "it was not. it is now"},
		{1, "update it once more to be sure, then you can relax"},
		{0, "still there. thank you!"},
	},
	{
		{0, "my reverse proxy drops the websocket after a minute, where do I start?"},
		{1, "the read timeout, nearly always. a lot of them give up after sixty seconds"},
		{2, "I had the same, and a ping every thirty seconds keeps it open even when nobody talks"},
		{0, "raised the read timeout to an hour and it has been up since lunch"},
	},
	{
		{0, "rsync copies everything again each night instead of using hardlinks, any ideas?"},
		{1, "is the previous backup on the same filesystem? hardlinks cannot cross from one pool to another"},
		{0, "no, I moved it to a second pool last week"},
		{1, "that is the reason. bring it back, or let the first run copy everything once and leave it alone after that"},
		{0, "brought it back, the last run took four minutes"},
	},
	{
		{0, "ssh still asks for a password even though I copied my key over"},
		{1, "check who can write to the .ssh folder, it has to be you and nobody else"},
		{2, "and ssh -v tells you which keys it offers, that is how I found mine"},
		{0, "the folder was open to everyone. works now, thanks"},
	},
	{
		{0, "the disk is full, but I can only account for half of it"},
		{1, "old logs? look in /var/log first"},
		{2, "or a deleted file that some program still holds open. restart the program and the space comes back"},
		{0, "it was the second one, 40 GB came back at once"},
		{1, "good catch, I always forget that one"},
	},
	{
		{0, "I committed to main instead of my branch, how do I move it?"},
		{1, "have you pushed yet?"},
		{0, "no, luckily"},
		{1, "make the branch where you are now, then move main back one commit. nothing gets lost"},
		{0, "that was a lot less scary than I expected"},
	},
	{
		{0, "how do I change my nick here?"},
		{1, "type /nick and the new name after it"},
		{0, "and if I want the old one back?"},
		{2, "the same again, as long as nobody else took it in the meantime"},
		{0, "nobody did. thanks for the patience"},
	},
	{
		{0, "is there a way to mute the announce channel without leaving it?"},
		{1, "pick mute in the menu of the channel, it stays in the list. if the menu says unmute, you are all set"},
		{0, "perfect, I only look in there on fridays"},
	},
	{
		{0, "what does the question mark after a star do in a regex?"},
		{1, "it makes the star take as little as it can instead of as much as it can"},
		{0, "so that is how my pattern swallowed half the file"},
		{2, "happens to everyone about once a month"},
	},
	{
		{0, "my laptop loses the wifi every time it wakes up, any hints?"},
		{1, "does it come back if you turn wifi off and on?"},
		{0, "yes, after ten seconds or so"},
		{1, "power saving on the wifi card, then. turn that off and let it sleep again"},
		{0, "it woke up connected this time, thank you"},
	},
	{
		{0, "my script works when I run it myself but not from cron"},
		{1, "cron starts with almost nothing set up, so use full paths for everything"},
		{2, "I send the output to a file as well, then I can read what it complained about"},
		{0, "it could not find python. the full path fixed it"},
	},
	{
		{0, "the build stops at a missing header and I have no idea which package it is in"},
		{1, "what is the header called?"},
		{0, "zlib.h"},
		{1, "then you want the development package for zlib, on most distros the normal one comes without headers"},
		{0, "it builds! ninety warnings, but it builds"},
		{2, "those are decorative"},
	},
}

var asides = []string{
	"did the bread rise in the end?",
	"thanks for the tip yesterday, it worked",
	"are you coming to book club on thursday?",
	"when you have a minute, could you look at my patch?",
	"you were right about the cable",
	"your turn to pick the board game",
	"saw this and thought of you, there is an owl on the office roof",
	"no hurry, just say when you are back",
}

var answers = []string{
	"same here",
	"works for me",
	"good question, more people are around in the evening",
	"no idea, but now I want to know too",
	"ha, classic",
	"did not know that, nice",
	"I think so, let me check",
	"give it another go, that often helps",
	"sounds good to me",
	"fair point",
	"depends on who you ask",
	"thanks, that made my day",
	"I was about to say the same thing",
	"tell us how it goes",
}

var projects = []string{
	"Fernpost", "Tinkettle", "Marrowgrid", "Lintpigeon", "Bramblenote", "Drizzlecast", "Mossclock", "Pebblecron",
	"Thistlepad", "Wobblechart", "Muffinpatch", "Crumbsheet", "Duskpaint", "Rustletree", "Gingerdeck", "Walnutwiki",
}

var changes = []string{
	"starts twice as fast on old laptops",
	"a dark theme and larger buttons",
	"Finnish and Welsh translations",
	"remembers the size and place of its window",
	"no more crash when the clocks change",
	"keyboard shortcuts for every menu",
	"uses less battery in the background",
	"clearer error messages, thanks to forty bug reports",
	"import and export as plain text",
	"search that forgives typos",
	"two small fixes and a new manual",
	"undo goes back a hundred steps",
}

var wanted = []string{
	"docs, translation, testing",
	"design, icons, accessibility",
	"packaging, testing, reviews",
	"first issues, mentors available",
}
