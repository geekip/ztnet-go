
import type { Session } from "~/lib/authTypes";
import Head from "next/head";
import React, { ReactElement } from "react";
import { LayoutPublic } from "~/components/layouts/layout";
import RegisterForm from "~/components/auth/registerForm";
import { useRouter } from "next/router";
import RegisterOrganizationInviteForm from "~/components/auth/registerOrganizationInvite";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { api } from "~/utils/api";

const Register = () => {
	const { data: globalOptions } = api.settings.getPublicOptions.useQuery();
	const title = `${globalOptions?.siteName} - Sign Up`;

	const t = useTranslations();
	const router = useRouter();
	const { organizationInvite } = router.query as { organizationInvite?: string };
	return (
		<div>
			<Head>
				<title>{title}</title>
				<meta name="description" content="ZTNET User Registration" />
				<meta name="robots" content="noindex, nofollow" />
			</Head>
			<div className="rounded-xl sm:border border-primary/50 sm:p-12 space-y-5 w-full shadow-xl">
				<h3 className="text-xl font-semibold">
					{t("authPages.signup.signUpWithCredentials")}
				</h3>
				{organizationInvite ? (
					<RegisterOrganizationInviteForm organizationInvite={organizationInvite} />
				) : (
					<RegisterForm />
				)}
				<div className="pt-5">
					<p className="mb-4">{t("authPages.signup.haveAnAccount")}</p>
					<Link href="/auth/login" className="underline">
						{t("authPages.signup.login")}
					</Link>
				</div>
				<div className="pt-5 text-center text-xs text-gray-400">
					<span>Copyright © {new Date().getFullYear()} Kodea Solutions</span>
				</div>
			</div>
		</div>
	);
};

interface Props {
	auth?: Session["user"];
}

Register.getLayout = function getLayout(page: ReactElement) {
	return <LayoutPublic>{page}</LayoutPublic>;
};

export default Register;
