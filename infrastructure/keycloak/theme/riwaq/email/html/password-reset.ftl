<#import "template.ftl" as layout>
<@layout.emailLayout><@layout.action title=msg("resetTitle", layout.org()) text=msg("resetText", layout.org()) button=msg("resetButton") /></@layout.emailLayout>
