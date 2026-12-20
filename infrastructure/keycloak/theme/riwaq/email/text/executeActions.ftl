<#ftl output_format="plainText">
<#assign o = msg("riwaqOrganization")>${msg("inviteText", (o == "riwaqOrganization")?then(msg("brand"), o))}

${link}

${msg("worksFor", linkExpirationFormatter(linkExpiration))}
${msg("ignore")}
