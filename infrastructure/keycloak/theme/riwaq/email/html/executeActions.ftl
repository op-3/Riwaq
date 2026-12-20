<#import "template.ftl" as layout>
<@layout.emailLayout><@layout.action title=msg("inviteTitle", layout.org()) text=msg("inviteText", layout.org()) button=msg("inviteButton") /></@layout.emailLayout>
