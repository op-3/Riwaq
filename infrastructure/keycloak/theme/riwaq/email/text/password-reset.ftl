<#ftl output_format="plainText">
<#assign o = msg("riwaqOrganization")>${msg("resetText", (o == "riwaqOrganization")?then(msg("brand"), o))}

${link}

${msg("worksFor", linkExpirationFormatter(linkExpiration))}
${msg("ignore")}
